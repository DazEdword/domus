package views

import (
	"bytes"
	"testing"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/ui"
	"github.com/stretchr/testify/assert"
)

func TestRenderMailVerifyPassed(t *testing.T) {
	var out bytes.Buffer
	RenderMailVerify(ui.NewPlain(&out, nil), "homelab", app.MailVerifySummary{
		Endpoint: "smtp.fastmail.com:465",
		Rows: []app.MailVerifyRow{
			{State: "passed", Rung: "resolve", Detail: "3.33.208.60"},
			{State: "skipped", Rung: "authenticate", Detail: "relay does not ask for credentials"},
		},
		Verified: true,
	})

	got := out.String()
	assert.Contains(t, got, "Mail relay: homelab — smtp.fastmail.com:465")
	assert.Contains(t, got, "RUNG")
	assert.Contains(t, got, "resolve")
	assert.Contains(t, got, "3.33.208.60")
	assert.Contains(t, got, "Relay handshake passed")
	assert.Contains(t, got, "SPF/DKIM", "a pass never claims deliverability")
}

func TestRenderMailVerifyFailed(t *testing.T) {
	var out bytes.Buffer
	RenderMailVerify(ui.NewPlain(&out, nil), "prod", app.MailVerifySummary{
		Endpoint: "smtp.example:587",
		Rows: []app.MailVerifyRow{
			{State: "failed", Rung: "authenticate", Detail: "relay refused the credentials (535 invalid)"},
		},
		Verified: false,
	})

	got := out.String()
	assert.Contains(t, got, "WARN: Relay not confirmed")
	assert.Contains(t, got, "authenticate")
	assert.NotContains(t, got, "handshake passed")
}
