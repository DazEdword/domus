package control

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func FuzzParseMiseTools(f *testing.F) {
	seeds := []string{
		"",
		"[tools]\n\"github:getsops/sops\" = \"3.13.3\"\n",
		"[tools]\nage = { version = \"1.3.2\", bin = \"age\" }\npipx:ansible-core = { version = \"2.19.3\", postinstall = \"x\" }\n",
		"[tools]\nsops = 3.13\n",
		"tools = not-a-table\n",
		"[tools]\n\"\" = \"x\"\n\"a=b\" = { version = \"\" }\n",
		"[[tools]]\nversion = \"array form\"\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := parseMiseTools(data)
		if err != nil {
			return
		}

		for _, tr := range m.Tools {
			assert.NotEmpty(t, tr.Pin, "a surviving entry must carry its pin")
			_, ok := m.Tool(tr.Key)
			assert.True(t, ok, "Tool(%q) must find what the parse produced", tr.Key)
			_ = tr.Name()
			_ = defaultExec(tr.Key)
		}

		for i := 1; i < len(m.Tools); i++ {
			pi, pj := displayIndex(m.Tools[i-1].Key), displayIndex(m.Tools[i].Key)
			if !assert.LessOrEqual(t, pi, pj, "display tiers must not reorder") {
				break
			}
			if pi == pj {
				assert.Less(t, m.Tools[i-1].Key, m.Tools[i].Key, "ties sort alphabetically")
			}
		}
	})
}
