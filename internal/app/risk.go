package app

import (
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
)

// Risk describes a gated operation: the details block to show plus the
// confirmation mode. Pure data any front end can render.
type Risk struct {
	// Prompt: the gate runs (unless force pre-approves).
	Prompt bool
	// Protected: a protected environment (prod, homelab); the details
	// block renders before the prompt.
	Protected bool
	// Title is the environment label, e.g. "prod (production)".
	Title string
	// Operation names the action, e.g. "deploy up (remote)".
	Operation string
	// Effect describes what happens if the operation proceeds.
	Effect string
	// Target is the remote endpoint "user@host:dir"; empty when local.
	Target string
	// Word makes the gate a typed-word prompt instead of yes/no.
	Word string
}

// newProtectedRisk builds the standard gate: prompt only on protected
// environments, remote target surfaced when set.
func newProtectedRisk(envName string, cfg *config.Deployment, operation, effect string) Risk {
	protected := env.EnvName(envName).IsProtected()
	r := Risk{
		Prompt:    protected,
		Protected: protected,
		Title:     envTitle(envName, cfg),
		Operation: operation,
		Effect:    effect,
	}
	if cfg.RemoteHost != "" {
		r.Target = fmt.Sprintf("%s@%s:%s", cfg.RemoteUser, cfg.RemoteHost, cfg.RemoteDir)
	}
	return r
}

// envTitle renders "prod (production)" when a display name exists, else the
// bare environment name.
func envTitle(envName string, cfg *config.Deployment) string {
	if cfg.DisplayName != "" {
		return envName + " (" + cfg.DisplayName + ")"
	}
	return envName
}

// UpRisk labels the deploy by its resolved routing mode (deploy.UsesRemote).
func UpRisk(envName string, cfg *config.Deployment, remote bool) Risk {
	operation, effect := "deploy up (local)", "docker compose pull + up -d"
	if remote {
		operation = "deploy up (remote)"
		effect = "rsync --delete of project files; docker compose pull + up -d"
	}
	return newProtectedRisk(envName, cfg, operation, effect)
}

func DownRisk(envName string, cfg *config.Deployment) Risk {
	return newProtectedRisk(envName, cfg, "deploy down", "all services stopped (data preserved)")
}

func RestartRisk(envName string, cfg *config.Deployment) Risk {
	return newProtectedRisk(envName, cfg, "deploy restart", "all services restarted (brief downtime)")
}

// BootstrapRisk gates the first-startup runner: it seeds directories,
// creates repositories and admin accounts, and may restart one service
// — all against a live stack, so protected environments confirm it the
// same way they confirm up/down/restart.
func BootstrapRisk(envName string, cfg *config.Deployment) Risk {
	return newProtectedRisk(envName, cfg, "deploy bootstrap",
		"first-startup steps run against the live stack: directory seed, backup repository init, admin signup, one service restart")
}

// DestroyRisk gates EVERY environment and requires typing "destroy".
func DestroyRisk(envName string, cfg *config.Deployment) Risk {
	r := newProtectedRisk(envName, cfg, "deploy destroy",
		"all services stopped AND data volumes permanently deleted")
	r.Prompt = true
	r.Word = "destroy"
	return r
}

// SecretsEditRisk / SecretsDecryptRisk guard plaintext exposure; the gate
// keys only off the protected-environment fact.
func SecretsEditRisk(envName string) Risk {
	return plaintextRisk(envName, "secrets edit", "plaintext secrets will be shown in your editor")
}

func SecretsDecryptRisk(envName string) Risk {
	return plaintextRisk(envName, "secrets decrypt", "decrypted secrets will be printed to stdout")
}

func BackupRisk(envNames []string, target string, streamed bool) Risk {
	protected := false
	for _, name := range envNames {
		if env.EnvName(name).IsProtected() {
			protected = true
			break
		}
	}
	effect := "a plaintext bundle (age identities + backup credentials) will be written to " + target
	if streamed {
		effect = "age identities and decrypted backup credentials will be stored as a tar bundle"
	}
	return Risk{
		Prompt:    protected,
		Protected: protected,
		Title:     strings.Join(envNames, ", "),
		Operation: "secrets backup",
		Effect:    effect,
	}
}

func plaintextRisk(envName, operation, effect string) Risk {
	protected := env.EnvName(envName).IsProtected()
	return Risk{
		Prompt:    protected,
		Protected: protected,
		Title:     envName,
		Operation: operation,
		Effect:    effect,
	}
}

// Approve runs the gate: details block, then yes/no or the typed word.
// force pre-approves silently. A decline prints "Cancelled" and returns
// proceed=false with no error — the caller does nothing.
func (s *Session) Approve(r Risk, force bool) (bool, error) {
	if !r.Prompt || force {
		return true, nil
	}
	s.UI.ShowRisk(r)
	ok, err := s.confirmGate(r)
	if err != nil {
		return false, err
	}
	if !ok {
		s.UI.Warn("Cancelled")
	}
	return ok, nil
}

// confirmGate asks the risk's question: a typed keyword when one is set, a
// yes/no otherwise.
func (s *Session) confirmGate(r Risk) (bool, error) {
	if r.Word != "" {
		return s.UI.ConfirmText(fmt.Sprintf("Type '%s' to confirm: ", r.Word), r.Word)
	}
	return s.UI.ConfirmYesNo("Proceed? [y/N] ")
}
