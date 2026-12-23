package mailclient

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/md4" //nolint:staticcheck // Required by NTLMv2 specification (MS-NLMP).
)

const (
	ntlmFlagUnicode            = 0x00000001
	ntlmFlagRequestTarget      = 0x00000004
	ntlmFlagNTLM               = 0x00000200
	ntlmFlagAlwaysSign         = 0x00008000
	ntlmFlagExtendedSessionSec = 0x00080000
	ntlmFlagTargetInfo         = 0x00800000
)

func splitUserDomain(raw string) (domain, user string) {
	raw = strings.TrimSpace(raw)
	if idx := strings.IndexByte(raw, '\\'); idx > 0 {
		return raw[:idx], raw[idx+1:]
	}
	return "", raw
}

func encodeUTF16LE(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[i*2:], v)
	}
	return b
}

func hmacMD5(key, data []byte) []byte {
	h := hmac.New(md5.New, key)
	_, _ = h.Write(data)
	return h.Sum(nil)
}

func ntlmNegotiateMessage() []byte {
	flags := uint32(ntlmFlagUnicode | ntlmFlagRequestTarget | ntlmFlagNTLM | ntlmFlagAlwaysSign | ntlmFlagExtendedSessionSec)
	msg := make([]byte, 32)
	copy(msg[0:8], "NTLMSSP\x00")
	binary.LittleEndian.PutUint32(msg[8:12], 1) // Type 1
	binary.LittleEndian.PutUint32(msg[12:16], flags)
	return msg
}

func ntlmAuthenticateMessage(challengeMsg []byte, domain, user, password string, now time.Time) ([]byte, error) {
	if len(challengeMsg) < 32 || string(challengeMsg[0:8]) != "NTLMSSP\x00" {
		return nil, errors.New("invalid NTLM challenge header")
	}
	if msgType := binary.LittleEndian.Uint32(challengeMsg[8:12]); msgType != 2 {
		return nil, fmt.Errorf("unexpected NTLM message type %d", msgType)
	}
	serverFlags := binary.LittleEndian.Uint32(challengeMsg[20:24])
	serverChallenge := challengeMsg[24:32]

	var targetInfo []byte
	if len(challengeMsg) >= 48 && (serverFlags&ntlmFlagTargetInfo) != 0 {
		tiLen := int(binary.LittleEndian.Uint16(challengeMsg[40:42]))
		tiOff := int(binary.LittleEndian.Uint32(challengeMsg[44:48]))
		if tiOff >= 0 && tiLen >= 0 && tiOff+tiLen <= len(challengeMsg) {
			targetInfo = challengeMsg[tiOff : tiOff+tiLen]
		}
	}

	// NTLMv2 hash = HMAC-MD5(MD4(UTF16LE(password)), UTF16LE(UPPER(user) + domain))
	h := md4.New()
	_, _ = h.Write(encodeUTF16LE(password))
	ntHash := h.Sum(nil)
	ntlmv2Key := hmacMD5(ntHash, encodeUTF16LE(strings.ToUpper(user)+domain))

	clientChallenge := make([]byte, 8)
	if _, err := rand.Read(clientChallenge); err != nil {
		return nil, err
	}
	// Windows FILETIME: 100-nanosecond intervals since 1601-01-01.
	const epochDiff = int64(11644473600)
	ft := uint64((now.UTC().Unix()+epochDiff)*10000000 + int64(now.UTC().Nanosecond()/100))

	// NTLMv2 client blob (MS-NLMP 2.2.2.7)
	blob := make([]byte, 0, 32+len(targetInfo)+4)
	blob = append(blob, 0x01, 0x01, 0x00, 0x00) // RespType=1, HiRespType=1, Reserved1=0
	blob = append(blob, 0x00, 0x00, 0x00, 0x00) // Reserved2=0
	ts := make([]byte, 8)
	binary.LittleEndian.PutUint64(ts, ft)
	blob = append(blob, ts...)
	blob = append(blob, clientChallenge...)
	blob = append(blob, 0x00, 0x00, 0x00, 0x00) // Reserved3=0
	blob = append(blob, targetInfo...)
	blob = append(blob, 0x00, 0x00, 0x00, 0x00) // End padding

	ntProofInput := make([]byte, 0, 8+len(blob))
	ntProofInput = append(ntProofInput, serverChallenge...)
	ntProofInput = append(ntProofInput, blob...)
	ntProofStr := hmacMD5(ntlmv2Key, ntProofInput)
	ntResp := append(ntProofStr, blob...)

	// LMv2 response = HMAC-MD5(ntlmv2Key, serverChallenge || clientChallenge) || clientChallenge
	lmInput := make([]byte, 0, 16)
	lmInput = append(lmInput, serverChallenge...)
	lmInput = append(lmInput, clientChallenge...)
	lmResp := append(hmacMD5(ntlmv2Key, lmInput), clientChallenge...)

	domainBytes := encodeUTF16LE(domain)
	userBytes := encodeUTF16LE(user)
	workstationBytes := encodeUTF16LE("OMB")

	const headerLen = 64
	off := headerLen
	putSecBuf := func(dst []byte, data []byte) {
		binary.LittleEndian.PutUint16(dst[0:2], uint16(len(data)))
		binary.LittleEndian.PutUint16(dst[2:4], uint16(len(data)))
		binary.LittleEndian.PutUint32(dst[4:8], uint32(off))
		off += len(data)
	}

	flags := uint32(ntlmFlagUnicode | ntlmFlagNTLM | ntlmFlagAlwaysSign | ntlmFlagExtendedSessionSec)
	if len(targetInfo) > 0 {
		flags |= ntlmFlagTargetInfo
	}

	hdr := make([]byte, headerLen)
	copy(hdr[0:8], "NTLMSSP\x00")
	binary.LittleEndian.PutUint32(hdr[8:12], 3) // Type 3
	putSecBuf(hdr[12:20], lmResp)
	putSecBuf(hdr[20:28], ntResp)
	putSecBuf(hdr[28:36], domainBytes)
	putSecBuf(hdr[36:44], userBytes)
	putSecBuf(hdr[44:52], workstationBytes)
	putSecBuf(hdr[52:60], nil) // EncryptedRandomSessionKey
	binary.LittleEndian.PutUint32(hdr[60:64], flags)

	out := make([]byte, 0, off)
	out = append(out, hdr...)
	out = append(out, lmResp...)
	out = append(out, ntResp...)
	out = append(out, domainBytes...)
	out = append(out, userBytes...)
	out = append(out, workstationBytes...)
	return out, nil
}

func extractNTLMChallenge(headers http.Header) ([]byte, error) {
	for _, h := range headers.Values("WWW-Authenticate") {
		for _, part := range strings.Split(h, ",") {
			p := strings.TrimSpace(part)
			if len(p) > 5 && strings.EqualFold(p[:5], "NTLM ") {
				raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(p[5:]))
				if err != nil {
					return nil, fmt.Errorf("decode NTLM challenge: %w", err)
				}
				return raw, nil
			}
		}
	}
	return nil, errors.New("server did not return NTLM challenge in WWW-Authenticate header")
}

func doHTTPWithNTLM(ctx context.Context, client *http.Client, reqURL, username, password string, body []byte, contentType string) (*http.Response, error) {
	// Step 1: Type 1 Negotiate (empty body POST to establish NTLM challenge on the same TCP connection).
	negB64 := base64.StdEncoding.EncodeToString(ntlmNegotiateMessage())
	req1, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, http.NoBody)
	if err != nil {
		return nil, err
	}
	req1.Header.Set("Authorization", "NTLM "+negB64)
	req1.Header.Set("Content-Type", contentType)
	req1.Header.Set("User-Agent", "OMB-MailClient/1.0")
	resp1, err := client.Do(req1)
	if err != nil {
		return nil, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp1.Body, 1<<20))
	resp1.Body.Close()

	if resp1.StatusCode != http.StatusUnauthorized {
		return nil, fmt.Errorf("EWS NTLM negotiate expected 401, got HTTP %d", resp1.StatusCode)
	}
	challenge, err := extractNTLMChallenge(resp1.Header)
	if err != nil {
		return nil, err
	}

	// Step 2: Type 3 Authenticate with the real SOAP body on the keep-alive connection.
	domain, user := splitUserDomain(username)
	authMsg, err := ntlmAuthenticateMessage(challenge, domain, user, password, time.Now())
	if err != nil {
		return nil, err
	}
	req2, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req2.Header.Set("Authorization", "NTLM "+base64.StdEncoding.EncodeToString(authMsg))
	req2.Header.Set("Content-Type", contentType)
	req2.Header.Set("User-Agent", "OMB-MailClient/1.0")
	return client.Do(req2)
}
