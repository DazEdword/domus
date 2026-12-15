package app

// User documentation lives in the domuscloud.cc site (the domus-website
// repo: content/docs/<section>/<slug>). Every interactive flow that can
// name a guide reads it from this one file — offers, faults, the welcome
// panel, the wizard's hints — so moving or adding a page is a single
// edit, and no surface ever hand-types a URL that could drift.

const (
	// DocsBase is the index every "I am lost" pointer uses.
	DocsBase = "https://domuscloud.cc/docs/"

	// Getting-started tutorial and the journey's whole map.
	DocsGettingStarted = DocsBase + "tutorials/getting-started/"
	DocsJourney        = DocsBase + "explanation/onboarding-journey/"

	// Preparation pages: the things the walk cannot do for the human.
	DocsHosting = DocsBase + "how-to/choose-hosting/"
	DocsDomain  = DocsBase + "how-to/prepare-a-domain/"
	DocsDesec   = DocsBase + "how-to/set-up-desec/"
	DocsSSH     = DocsBase + "how-to/prepare-ssh/"
	DocsSMTP    = DocsBase + "how-to/prepare-smtp/"
	DocsB2      = DocsBase + "how-to/prepare-backblaze-b2/"

	DocsPasswordBreakGlass = DocsBase + "how-to/reset-a-password-break-glass/"

	// Stage guides: what each open row does and requires.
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
