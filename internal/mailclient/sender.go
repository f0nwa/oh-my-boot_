package mailclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

func isAmbiguousNetworkErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return false
}

// Send delivers msg according to cfg.Mode ("ews", "smtp", or "ews_smtp").
func Send(ctx context.Context, cfg Config, msg Message) (SendResult, error) {
	if len(msg.To) == 0 {
		return SendResult{}, errors.New("at least one recipient is required")
	}
	if strings.TrimSpace(msg.Subject) == "" {
		return SendResult{}, errors.New("email subject is required")
	}
	if err := ValidateConfig(cfg); err != nil {
		return SendResult{}, err
	}
	start := time.Now()
	switch cfg.Mode {
	case ModeEWS:
		err := sendViaEWS(ctx, cfg, msg)
		return SendResult{Transport: ModeEWS, Duration: time.Since(start)}, err
	case ModeSMTP:
		err := sendViaSMTP(ctx, cfg, msg)
		return SendResult{Transport: ModeSMTP, Duration: time.Since(start)}, err
	case ModeEWSSMTP:
		ewsErr := sendViaEWS(ctx, cfg, msg)
		if ewsErr == nil {
			return SendResult{Transport: ModeEWS, Duration: time.Since(start)}, nil
		}
		smtpErr := sendViaSMTP(ctx, cfg, msg)
		res := SendResult{
			Transport:         ModeSMTP,
			FallbackUsed:      true,
			PrimaryError:      ewsErr.Error(),
			PossibleDuplicate: isAmbiguousNetworkErr(ewsErr),
			Duration:          time.Since(start),
		}
		if smtpErr != nil {
			return res, fmt.Errorf("EWS failed (%v); SMTP fallback failed (%w)", ewsErr, smtpErr)
		}
		return res, nil
	default:
		return SendResult{}, fmt.Errorf("unsupported mail mode %q", cfg.Mode)
	}
}
