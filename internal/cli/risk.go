package cli

import (
	"fmt"

	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/spf13/cobra"
)

// risk is the CLI-local description of a gated operation: the details block
// a user should see plus the confirmation gate to run before the command
type risk struct {
	// prompt is true when the gate must run (unless force pre-approves).
	prompt bool
	// protected marks a protected environment (prod, homelab), whose
	// details block is rendered before the prompt.
	protected bool
	// title is the environment label, e.g. "prod (production)".
	title string
	// operation names the action, e.g. "deploy up (remote)".
	operation string
	// effect describes what happens if the operation proceeds.
	effect string
	// target is the remote endpoint "user@host:dir"; empty when local.
	target string
	// word, when set, makes the gate a typed-word prompt instead of yes/no.
	word string
}

// protectedRisk builds the standard protected-environment gate: prompt only
// on protected environments, with the remote target surfaced when set.
func protectedRisk(envName string, cfg *config.Deployment, operation, effect string) risk {
	protected := env.EnvName(envName).IsProtected()
	r := risk{
		prompt:    protected,
		protected: protected,
		title:     envTitle(envName, cfg),
		operation: operation,
		effect:    effect,
	}
	if cfg.RemoteHost != "" {
		r.target = fmt.Sprintf("%s@%s:%s", cfg.RemoteUser, cfg.RemoteHost, cfg.RemoteDir)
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

// upRisk labels the deploy by its resolved routing mode (deploy.UsesRemote).
func upRisk(envName string, cfg *config.Deployment, remote bool) risk {
	operation, effect := "deploy up (local)", "docker compose pull + up -d"
	if remote {
		operation = "deploy up (remote)"
		effect = "rsync --delete of project files; docker compose pull + up -d"
	}
	return protectedRisk(envName, cfg, operation, effect)
}

func downRisk(envName string, cfg *config.Deployment) risk {
	return protectedRisk(envName, cfg, "deploy down", "all services stopped (data preserved)")
}

func restartRisk(envName string, cfg *config.Deployment) risk {
	return protectedRisk(envName, cfg, "deploy restart", "all services restarted (brief downtime)")
}

// destroyRisk is gated for EVERY environment (not just protected ones) and
// requires typing the word "destroy".
func destroyRisk(envName string, cfg *config.Deployment) risk {
	r := protectedRisk(envName, cfg, "deploy destroy",
		"all services stopped AND data volumes permanently deleted")
	r.prompt = true
	r.word = "destroy"
	return r
}

// secretsEditRisk / secretsDecryptRisk guard plaintext exposure. No config is
// needed: the secrets paths are domain internals the service reports on with
// typed errors, so the gate keys only off the protected-environment fact.
func secretsEditRisk(envName string) risk {
	return plaintextRisk(envName, "secrets edit", "plaintext secrets will be shown in your editor")
}

func secretsDecryptRisk(envName string) risk {
	return plaintextRisk(envName, "secrets decrypt", "decrypted secrets will be printed to stdout")
}

func plaintextRisk(envName, operation, effect string) risk {
	protected := env.EnvName(envName).IsProtected()
	return risk{
		prompt:    protected,
		protected: protected,
		title:     envName,
		operation: operation,
		effect:    effect,
	}
}

// addForceFlag declares the shared skip-confirmation flag on a gated
// command: --force/-y everywhere, so the escape hatch never has two names.
// desc distinguishes protected-environment gates from always-on prompts.
func addForceFlag(cmd *cobra.Command, target *bool, desc string) {
	cmd.Flags().BoolVarP(target, "force", "y", false, desc)
}

// approve runs the confirmation checks: the protected-environment details
// block, then the yes/no or typed-word gate. force pre-approves without
// rendering or prompting. A decline prints "Cancelled" and returns
// proceed=false (nil error) — the caller simply does nothing.
func (c *RootCommand) approve(r risk, force bool) (bool, error) {
	if !r.prompt || force {
		return true, nil
	}
	c.renderRiskDetails(r)
	ok, err := c.confirmGate(r)
	if err != nil {
		return false, err
	}
	if !ok {
		c.render.Warn("Cancelled")
	}
	return ok, nil
}

// renderRiskDetails prints the protected-environment details block: title,
// operation, remote target when set, and effect.
func (c *RootCommand) renderRiskDetails(r risk) {
	if !r.protected {
		return
	}
	c.render.Warn("Protected environment: " + r.title)
	c.render.Note("  Operation: " + r.operation)
	if r.target != "" {
		c.render.Note("  Target:    " + r.target)
	}
	c.render.Note("  Effect:    " + r.effect)
}

// confirmGate asks the risk's question: a typed keyword when one is set, a
// yes/no otherwise.
func (c *RootCommand) confirmGate(r risk) (bool, error) {
	if r.word != "" {
		return c.render.ConfirmText(fmt.Sprintf("Type '%s' to confirm: ", r.word), r.word)
	}
	return c.render.ConfirmYesNo("Proceed? [y/N] ")
}
