package views

import (
	"fmt"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/ui"
)

// RenderMailVerify prints the outbound-relay handshake ladder: STATE,
// RUNG, DETAIL. The headline names the endpoint; the closing line is the
// honest verdict — a passed handshake still says deliverability is the
// sign-off's job, never a claim the mail arrived.
func RenderMailVerify(r ui.Renderer, envName string, res app.MailVerifySummary) {
	r.Blank()
	r.Header(fmt.Sprintf("Mail relay: %s — %s", envName, res.Endpoint))

	cells := make([][]string, 0, len(res.Rows))
	for _, row := range res.Rows {
		cells = append(cells, []string{row.State, row.Rung, row.Detail})
	}
	r.Table(ui.Table{
		Headers:   []string{"STATE", "RUNG", "PROOF"},
		Rows:      cells,
		StatusCol: 0,
	})

	if res.Verified {
		r.Note("Relay handshake passed — the configuration works. Whether mail reaches inboxes")
		r.Note("is SPF/DKIM, proven by the sign-off guide's live password reset.")
		return
	}
	r.Warn("Relay not confirmed — fix the first failed rung and re-run the walk.")
}
