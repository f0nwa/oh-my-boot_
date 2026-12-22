package control

import (
	"bytes"
	"encoding/json"
	"testing"

	"omb/internal/mailclient"
)

func TestMailConfigDefaultsAndRecipients(t *testing.T) {
	cfg := normalizeMailConfig(MailConfig{
		DefaultRecipients: "ops@example.invalid, helpdesk@example.invalid",
		ReportsRecipients: "reports@example.invalid",
	})
	if cfg.EWSAuth != mailclient.EWSAuthNTLM || cfg.SMTPPort != 587 || cfg.SMTPTLS != mailclient.SMTPTLSStartTLS {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	rcpts, err := cfg.EffectiveRecipients(cfg.ReportsRecipients)
	if err != nil || len(rcpts) != 1 || rcpts[0] != "reports@example.invalid" {
		t.Fatalf("unexpected override recipients: %v %v", rcpts, err)
	}
	def, err := cfg.EffectiveRecipients("")
	if err != nil || len(def) != 2 {
		t.Fatalf("unexpected default recipients: %v %v", def, err)
	}

	// SecretBox round-trip for MailSecrets.
	box, err := NewSecretBox(bytes.Repeat([]byte{0x5a}, 32))
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	orig := MailSecrets{EWSPassword: "ews-secret", SMTPPassword: "smtp-secret"}
	raw, _ := json.Marshal(orig)
	enc, err := box.Encrypt(mailSecretsAAD, raw)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	plain, err := box.Decrypt(mailSecretsAAD, enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	var decoded MailSecrets
	if err := json.Unmarshal(plain, &decoded); err != nil || decoded != orig {
		t.Fatalf("decoded secrets mismatch: %+v err=%v", decoded, err)
	}
}
