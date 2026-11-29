package control

import (
	"context"
	"sort"
	"strings"
)

// SystemTool is a tool mise must not own: git and rsync belong to the OS
// package manager (or, on macOS, Homebrew). The floor is the version whose
// features domus actually uses — rsync's --no-g, for one — and a tool
// below it is a warning, never a removal candidate.
type SystemTool struct {
	Name string
	Min  string
	// pkgs maps package-manager id → package name. A missing entry means
	// "no known package here; the user must provide it".
	pkgs map[string]string
}

// systemTools is the control-node floor table. Keys match PkgManager.ID.
var systemTools = []SystemTool{
	{Name: "git", Min: "2.30.0", pkgs: map[string]string{
		"apt": "git", "dnf": "git", "yum": "git", "pacman": "git",
		"zypper": "git", "apk": "git", "brew": "git",
	}},
	{Name: "rsync", Min: "3.1.0", pkgs: map[string]string{
		"apt": "rsync", "dnf": "rsync", "yum": "rsync", "pacman": "rsync",
		"zypper": "rsync", "apk": "rsync", "brew": "rsync",
	}},
}

// PkgManager is a detected package manager and how to install through it.
type PkgManager struct {
	ID      string // "apt" | "dnf" | ... | "brew"
	Binary  string // the executable it was detected by
	Sudo    bool   // whether installs need privilege elevation
	Default bool   // true when this is only the fallback guess
}

// pkgManagers is the detection table in probe order. apt/dnf/pacman/zypper/
// apk are detected by their binaries; brew by PATH presence (macOS hosts
// check it first: on a brew machine git usually comes from brew, not apt).
var pkgManagers = []PkgManager{
	{ID: "brew", Binary: "brew"},
	{ID: "apt", Binary: "apt-get"},
	{ID: "dnf", Binary: "dnf"},
	{ID: "yum", Binary: "yum"},
	{ID: "pacman", Binary: "pacman"},
	{ID: "zypper", Binary: "zypper"},
	{ID: "apk", Binary: "apk"},
}

// detectPkgManager returns the machine's package manager, or false when
// nothing recognizable is installed.
func (s *Service) detectPkgManager() (PkgManager, bool) {
	for _, pm := range pkgManagers {
		if _, err := s.LookPath(pm.Binary); err == nil {
			pm.Sudo = pm.ID != "brew" && s.Getenv("USER") != "root"
			return pm, true
		}
	}
	return PkgManager{}, false
}

// installCommand is the copy-pasteable line that installs the named
// packages. sudo is prefixed only when the detected manager needs it.
func installCommand(pm PkgManager, tool SystemTool) (string, bool) {
	pkg, ok := tool.pkgs[pm.ID]
	if !ok {
		return "", false
	}
	args := []string{}
	if pm.Sudo {
		args = append(args, "sudo")
	}
	switch pm.ID {
	case "apt":
		args = append(args, "apt-get", "install", "-y", pkg)
	case "apk":
		args = append(args, "apk", "add", pkg)
	case "pacman":
		args = append(args, "pacman", "-S", "--noconfirm", pkg)
	default: // dnf/yum/zypper/brew all take `install <pkg>`
		args = append(args, pm.Binary, "install", "-y", pkg)
	}
	return strings.Join(args, " "), true
}

// pkgInstallPlan groups the missing system tools under one install line,
// sorted for stable output, or returns ok=false when any tool has no
// known package for this manager (the user must resolve it themselves).
func pkgInstallPlan(pm PkgManager, tools []SystemTool) (string, bool) {
	var pkgs []string
	for _, t := range tools {
		pkg, ok := t.pkgs[pm.ID]
		if !ok {
			return "", false
		}
		pkgs = append(pkgs, pkg)
	}
	if len(pkgs) == 0 {
		return "", false
	}
	sort.Strings(pkgs)
	args := []string{}
	if pm.Sudo {
		args = append(args, "sudo")
	}
	switch pm.ID {
	case "apt":
		args = append(args, "apt-get", "install", "-y")
	case "apk":
		args = append(args, "apk", "add")
	case "pacman":
		args = append(args, "pacman", "-S", "--noconfirm")
	default:
		args = append(args, pm.Binary, "install", "-y")
	}
	return strings.Join(append(args, pkgs...), " "), true
}

// runInstall executes a plan line ("sudo apt-get install -y git rsync")
// through the shell so sudo attaches to the real terminal.
func (s *Service) runInstall(ctx context.Context, line string) error {
	return s.Exec.RunStream(ctx, s.streamOpts(), "sh", "-c", line)
}
