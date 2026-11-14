//go:build mage

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"
)

type Format mg.Namespace

// Run formats all code (Go, Ansible, YAML, Markdown).
// Usage: mage format:run
func (Format) Run() error {
	println(headerStyle.Render("▸ Formatting Go files..."))
	if err := sh.Run("golangci-lint", "run", "--build-tags", "mage", "--fix", "./..."); err != nil {
		return fmt.Errorf("go formatting failed: %w", err)
	}

	paths := GetPaths("")
	e2eDir := filepath.Join(paths.ProjectRoot, "tests", "e2e")

	println(headerStyle.Render("▸ Formatting Ansible files..."))
	ansibleDir := filepath.Join(staticDeployDir(), "provision", "vps", "ansible")
	cmd := exec.Command("ansible-lint", "--fix", ansibleDir)
	cmd.Stderr = io.Discard
	cmd.Run() //nolint:errcheck // ansible-lint may exit non-zero for unfixable issues

	println(headerStyle.Render("▸ Formatting YAML and Markdown files..."))
	yamlDirs := []string{staticDeployDir(), filepath.Join(repoRoot(), "project.sample.yaml")}
	for _, dir := range yamlDirs {
		if err := sh.Run("npx", "prettier", "--write", dir); err != nil {
			return fmt.Errorf("prettier formatting failed for %s: %w", dir, err)
		}
	}

	println(headerStyle.Render("▸ Formatting TypeScript files..."))
	nodeBin := filepath.Join(e2eDir, "node_modules", ".bin")
	env := append(os.Environ(), "PATH="+nodeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	fmtCmd := exec.Command(filepath.Join(nodeBin, "prettier"), "--write", ".")
	fmtCmd.Dir = e2eDir
	fmtCmd.Env = env
	fmtCmd.Stdout = os.Stdout
	fmtCmd.Stderr = os.Stderr
	fmtCmd.Run() //nolint:errcheck // prettier write may exit non-zero for unfixable issues

	println(successStyle.Render("✓ Formatting complete"))
	println(infoStyle.Render("ℹ Run 'mage lint:ansible' to see remaining ansible issues that need manual fixing"))

	return nil
}
