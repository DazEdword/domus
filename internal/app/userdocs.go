package app

// User documentation URLs live in the domuscloud.cc site.

const (
	// DocsBase is the documentation index.
	DocsBase = "https://domuscloud.cc/docs/"

	// Overview and journey guides.
	DocsGettingStarted = DocsBase + "tutorials/getting-started/"
	DocsArchitecture   = DocsBase + "explanation/architecture/"
	DocsJourney        = DocsBase + "explanation/onboarding-journey/"

	// Preparation guides.
	DocsHosting = DocsBase + "how-to/choose-hosting/"
	DocsDomain  = DocsBase + "how-to/prepare-a-domain/"
	DocsDesec   = DocsBase + "how-to/set-up-desec/"
	DocsSSH     = DocsBase + "how-to/prepare-ssh/"
	DocsSMTP    = DocsBase + "how-to/prepare-smtp/"
	DocsB2      = DocsBase + "how-to/prepare-backblaze-b2/"

	DocsPasswordBreakGlass = DocsBase + "how-to/reset-a-password-break-glass/"

	// Stage guides.
	DocsStartProject = DocsBase + "how-to/start-a-project/"
	DocsToolchain    = DocsBase + "explanation/mise-toolchain/"
	DocsProvision    = DocsBase + "how-to/provision-a-host/"
	DocsDeploy       = DocsBase + "how-to/deploy-an-environment/"
	DocsKeys         = DocsBase + "how-to/back-up-your-keys/"
	DocsSecrets      = DocsBase + "how-to/manage-secrets/"
	DocsBootstrap    = DocsBase + "how-to/bootstrap-apps/"
	DocsSignOff      = DocsBase + "how-to/sign-off-the-stack/"
	DocsInvite       = DocsBase + "how-to/invite-your-family/"
)
