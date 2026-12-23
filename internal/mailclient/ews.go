package mailclient

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

type ewsEnvelope struct {
	XMLName xml.Name `xml:"soap:Envelope"`
	SoapNS  string   `xml:"xmlns:soap,attr"`
	TypesNS string   `xml:"xmlns:t,attr"`
	MsgNS   string   `xml:"xmlns:m,attr"`
	Body    ewsBody  `xml:"soap:Body"`
}

type ewsBody struct {
	CreateItem ewsCreateItem `xml:"m:CreateItem"`
}

type ewsCreateItem struct {
	MessageDisposition string       `xml:"MessageDisposition,attr"`
	Items              ewsItemsWrap `xml:"m:Items"`
}

type ewsItemsWrap struct {
	Message ewsMessage `xml:"t:Message"`
}

type ewsMessage struct {
	Subject      string           `xml:"t:Subject"`
	Body         ewsMessageBody   `xml:"t:Body"`
	ToRecipients ewsToRecipients  `xml:"t:ToRecipients"`
}

type ewsMessageBody struct {
	BodyType string `xml:"BodyType,attr"`
	Content  string `xml:",chardata"`
}

type ewsToRecipients struct {
	Mailboxes []ewsMailbox `xml:"t:Mailbox"`
}

type ewsMailbox struct {
	EmailAddress string `xml:"t:EmailAddress"`
}

func buildEWSCreateItemSOAP(msg Message, saveCopy bool) ([]byte, error) {
	disp := "SendOnly"
	if saveCopy {
		disp = "SendAndSaveCopy"
	}
	bodyType := "HTML"
	content := msg.HTMLBody
	if strings.TrimSpace(content) == "" {
		bodyType = "Text"
		content = msg.TextBody
	}
	mailboxes := make([]ewsMailbox, 0, len(msg.To))
	for _, rcpt := range msg.To {
		mailboxes = append(mailboxes, ewsMailbox{EmailAddress: rcpt})
	}
	env := ewsEnvelope{
		SoapNS:  "http://schemas.xmlsoap.org/soap/envelope/",
		TypesNS: "http://schemas.microsoft.com/exchange/services/2006/types",
		MsgNS:   "http://schemas.microsoft.com/exchange/services/2006/messages",
		Body: ewsBody{
			CreateItem: ewsCreateItem{
				MessageDisposition: disp,
				Items: ewsItemsWrap{
					Message: ewsMessage{
						Subject:      msg.Subject,
						Body:         ewsMessageBody{BodyType: bodyType, Content: content},
						ToRecipients: ewsToRecipients{Mailboxes: mailboxes},
					},
				},
			},
		},
	}
	raw, err := xml.Marshal(env)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), raw...), nil
}

type ewsResponseEnvelope struct {
	Body struct {
		Fault *struct {
			FaultCode   string `xml:"faultcode"`
			FaultString string `xml:"faultstring"`
		} `xml:"Fault"`
		CreateItemResponse *struct {
			ResponseMessages struct {
				CreateItemResponseMessage []struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					ResponseCode  string `xml:"ResponseCode"`
					MessageText   string `xml:"MessageText"`
				} `xml:"CreateItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"CreateItemResponse"`
	} `xml:"Body"`
}

func parseEWSCreateItemResponse(body []byte) error {
	var resp ewsResponseEnvelope
	if err := xml.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("invalid EWS XML response: %w", err)
	}
	if resp.Body.Fault != nil {
		msg := strings.TrimSpace(resp.Body.Fault.FaultString)
		if msg == "" {
			msg = resp.Body.Fault.FaultCode
		}
		return fmt.Errorf("EWS SOAP fault: %s", msg)
	}
	if resp.Body.CreateItemResponse == nil || len(resp.Body.CreateItemResponse.ResponseMessages.CreateItemResponseMessage) == 0 {
		return errors.New("EWS response missing CreateItemResponseMessage")
	}
	for _, m := range resp.Body.CreateItemResponse.ResponseMessages.CreateItemResponseMessage {
		if !strings.EqualFold(m.ResponseClass, "Success") {
			code := strings.TrimSpace(m.ResponseCode)
			txt := strings.TrimSpace(m.MessageText)
			if code != "" && txt != "" {
				return fmt.Errorf("EWS %s: %s", code, txt)
			}
			if txt != "" {
				return fmt.Errorf("EWS error: %s", txt)
			}
			return fmt.Errorf("EWS returned ResponseClass=%q", m.ResponseClass)
		}
	}
	return nil
}

func sendViaEWS(ctx context.Context, cfg Config, msg Message) error {
	u, err := url.Parse(strings.TrimSpace(cfg.EWSURL))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("EWS URL must be a valid https:// address")
	}
	tlsCfg, err := buildTLSConfig(cfg.CAPEM, u.Hostname())
	if err != nil {
		return err
	}
	timeout := effectiveTimeout(cfg.Timeout)
	tr := &http.Transport{
		TLSClientConfig:     tlsCfg,
		MaxIdleConns:        2,
		MaxIdleConnsPerHost: 2,
		DialContext:         (&net.Dialer{Timeout: timeout}).DialContext,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}

	payload, err := buildEWSCreateItemSOAP(msg, cfg.EWSSaveCopy)
	if err != nil {
		return err
	}
	const contentType = "text/xml; charset=utf-8"

	authMode := cfg.EWSAuth
	if authMode == "" {
		authMode = EWSAuthNTLM
	}

	var resp *http.Response
	switch authMode {
	case EWSAuthNTLM:
		resp, err = doHTTPWithNTLM(ctx, client, u.String(), cfg.EWSUsername, cfg.EWSPassword, payload, contentType)
	case EWSAuthBasic:
		req, rerr := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
		if rerr != nil {
			return rerr
		}
		req.SetBasicAuth(cfg.EWSUsername, cfg.EWSPassword)
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("User-Agent", "OMB-MailClient/1.0")
		resp, err = client.Do(req)
	default:
		return fmt.Errorf("unsupported EWS auth %q", authMode)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return errors.New("EWS HTTP 401 Unauthorized (check credentials and auth method)")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if ferr := parseEWSCreateItemResponse(respBody); ferr != nil && strings.HasPrefix(ferr.Error(), "EWS SOAP fault:") {
			return fmt.Errorf("EWS HTTP %d: %w", resp.StatusCode, ferr)
		}
		return fmt.Errorf("EWS HTTP %d", resp.StatusCode)
	}
	return parseEWSCreateItemResponse(respBody)
}
