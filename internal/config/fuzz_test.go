package config

import (
	"testing"
)

func FuzzLoadProject(f *testing.F) {
	seeds := [][]byte{
		[]byte("shared: {}\n"),
		[]byte("invalid: yaml: content: ["),
		[]byte("environments:\n  dev:\n    name: dev\n"),
		[]byte(`shared:
  branding:
    domain: "example.com"
  timezone: Etc/UTC
environments:
  dev:
    name: dev
  prod:
    name: prod
    remote_host: "192.0.2.1"
    remote_user: "admin"
`),
		[]byte("a: &x [*x, *x]\nb: &y [*y, *y]\nc: [*a, *b]\n"),
		[]byte("\xff\xfe garbage \x00 bytes"),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		path := writeTestConfig(t, string(data))
		proj, err := (&Manager{}).Load(path)
		if err != nil {
			return
		}
		// A successful load stays walkable downstream.
		for _, name := range proj.SortedEnvironmentNames() {
			env := proj.Environments[name] // local copy: pointer methods need an address
			_ = env.InternalAccessURLs()
			_ = env.AdminCandidates()
		}
	})
}
