# E2E Integration Tests

Playwright-based integration tests for Domus services.

## Dev Dependencies

### Required on the host machine

- **Node.js 18+** (with npm)
- **Playwright browsers** — installed automatically by `mage test:e2e` via `npx playwright install chromium`
  - Downloads Chromium to `~/.cache/ms-playwright/`
  - Downloads FFmpeg and Chrome Headless Shell alongside it

### System libraries (Chromium runtime)

Playwright's Chromium requires these system libraries. On Debian/Ubuntu:

```bash
sudo apt-get install -y \
  libnss3 libatk1.0-0 libatk-bridge2.0-0 libcups2 libdrm2 \
  libxkbcommon0 libxcomposite1 libxdamage1 libxrandr2 \
  libgbm1 libpango-1.0-0 libcairo2 libasound2 libxshmfence1
```

> **Note:** `mage test:e2e` runs `npx playwright install chromium` (without `--with-deps`) to avoid requiring sudo. If you get browser launch errors, install the system libraries above manually. Alternatively, run `npx playwright install --with-deps chromium` once with sudo.

## Prerequisites

- Dev instance scaffolded: `mage demo:bootstrap` — the CI e2e job runs this exact command, so local and CI share one bootstrap path
- Dev environment running: `mage demo:up` (`mage test:e2e` also boots it on demand)
- LLDAP users must be seeded: `docker compose exec lldap /app/bootstrap.sh`
- Local DNS must resolve `.dev.home` domains (via `/etc/hosts` or router config):

  ```text
  127.0.0.1 dev.local auth.dev.home calendar.dev.home contacts.dev.home photos.dev.home drive.dev.home wiki.dev.home accounting.dev.home
  ```

## Running Tests

```bash
# Via Mage (recommended)
mage test:e2e          # Headless (auto-deploys dev env first)
mage test:e2eheaded    # With visible browser (auto-deploys dev env first)

# Direct npm scripts
npm test               # Headless
npm run test:ui        # UI mode
npm run test:headed    # With visible browser
npm run test:debug     # Debug mode
```

## Test Users

See `deploy/configs/lldap/bootstrap/dev/user-configs`

## Service URLs

Service tests target reverse proxy URLs (through Caddy + Authelia SSO):

| Service                  | URL                         |
| ------------------------ | --------------------------- |
| Authelia (SSO)           | https://auth.dev.home       |
| Calendar (Radicale)      | https://calendar.dev.home   |
| Contacts (Radicale)      | https://contacts.dev.home   |
| Photos (Immich)          | https://photos.dev.home     |
| Drive (Seafile)          | https://drive.dev.home      |
| Wiki (AFFiNE)            | https://wiki.dev.home       |
| Accounting (Firefly III) | https://accounting.dev.home |
| LLDAP (direct)           | http://localhost:17170      |

## Structure

```text
tests/e2e/
├── fixtures/
│   ├── auth.ts              # Auth test helpers
│   ├── immich-api.ts        # Immich API client for seeding/cleanup
│   ├── services.ts          # Service URL configuration
│   ├── users.ts             # Test user credentials
│   └── images/              # Seed images for behavior tests
│       ├── lion-king.jpg
│       └── pingu.jpg
├── helpers/
│   ├── run-context.ts         # Run marker and cleanup registry
│   ├── immich-bootstrap.ts    # First-admin bootstrap required before OAuth works
│   └── immich-ui.ts           # SSO-tolerant Immich app-shell navigation
├── pages/                   # Page Object Models
│   ├── authelia.page.ts
│   ├── lldap.page.ts
│   ├── radicale.page.ts
│   ├── immich.page.ts
│   ├── seafile.page.ts
│   ├── firefly.page.ts
│   └── affine.page.ts
├── tests/
│   ├── auth.setup.ts        # Setup: login via Authelia, save session
│   ├── immich-api.setup.ts  # Setup: create Immich API key for seeding
│   ├── services/            # Authenticated service tests
│   │   ├── services.health.spec.ts
│   │   └── services.navigation.spec.ts
│   ├── behaviors/           # Behavior tests (API-seeded, UI-verified)
│   │   └── immich/
│   │       ├── immich.upload.spec.ts   # Upload → timeline verification
│   │       └── immich.search.spec.ts   # Tag → search verification
│   └── ldap/                # Direct LLDAP admin tests
│       └── lldap.admin.spec.ts
├── playwright.config.ts
└── package.json
```

## Behavior Tests

Behavior tests verify end-to-end user workflows by:

1. **Arranging** data via the Immich API (upload, tag, etc.)
2. **Acting** through the UI (navigate, search, etc.)
3. **Asserting** via UI locators (thumbnails, search results, etc.)

### Immich Behavior Tests

- **Upload test**: Uploads an image via API, verifies it appears in the timeline
- **Search test**: Uploads and tags an image via API, searches by tag in UI, verifies result

The API key for seeding is created automatically during test setup via OAuth. The key is cached in `playwright/.auth/immich-api-key.json` and reused across test runs.

Alternatively, you can provide the API key via environment variable:

```bash
export IMMICH_API_KEY=your-api-key-here
npm test
```

This is useful in CI environments where you might want to pre-provision the key or avoid the OAuth flow.
