# Production Operations Guide

Per-environment operations for a deployed stack. The examples use `prod`; swap `-e prod`
for `-e homelab` and the same flows apply — the differences are TLS mode (DNS-01 vs
HTTP-01), auth posture (one- vs two-factor), and the extra local backup copy in homelab.

## Authelia Admin

Authelia is the SSO/OIDC provider for all services. User management is done via **LLDAP** (Lightweight LDAP), not YAML files.

### Adding a New User

#### 1. Access LLDAP Admin UI

LLDAP is **not** exposed publicly — no subdomain routes to it in either hosting
model. Access it via SSH tunnel (user/host = the environment's `remote_user`/`remote_host` from `project.yaml`):

```bash
ssh -L 17170:localhost:17170 <remote_user>@<remote_host>
```

Then open `http://localhost:17170` in your browser.

#### 2. Login to LLDAP

- Username: `admin`
- Password: `domus secrets decrypt -e <env> -y | grep LLDAP_ADMIN_PASSWORD`

#### 3. Create User via Web UI

- Go to **Users → Create User**
- Fill in username, email, display name
- Set an initial password
- Add to groups (`admin` or `family`)

#### 4. Share the temporary password

Send the temporary password to the user out-of-band. They should change it immediately via **Settings → Change Password** after logging in.

### Adding Users via Bootstrap Script (Declarative)

Users are declared in **`project.yaml`** under `lldap.users` (and `lldap.groups`);
`domus env generate -e <env>` renders them into
`deploy/configs/lldap/bootstrap/<env>/user-configs/` — never hand-write those JSON
files, they carry the generated-managed baseline and a redeploy rsyncs the tree.

```yaml
# project.yaml — environments.<env>
lldap:
  users:
    - { id: newuser, email: user@example.net, display_name: New User, groups: [family] }
```

Then regenerate, deploy, and seed:

```bash
domus env generate -e prod
domus deploy up -e prod
domus deploy shell lldap -e prod     # then: /app/bootstrap.sh
```

`domus init` already seeds this list from your "expected users" answers; the LLDAP
web UI remains the quick path for one-offs.

### Removing a User

- **Web UI**: Go to Users → Select user → Delete
- **Declarative**: remove the entry from `lldap.users` in `project.yaml`, regenerate
  and re-run bootstrap (removes the config; does not delete existing users)

### Resetting a Password

- **Web UI**: Go to Users → Select user → Set Password
- Users can also reset their own passwords via email if SMTP is configured

### Groups

| Group    | Access                      |
| -------- | --------------------------- |
| `admin`  | Full access to all services |
| `family` | Access to shared services   |

**Important:**

- LLDAP is only accessible via SSH tunnel — no public subdomain
- User passwords are stored in LLDAP's SQLite database, not in config files
- Adding/modifying users via LLDAP UI will **not** affect existing users' passwords
- The `users_database.yml` files are deprecated and excluded from rsync

## Seafile Admin

### Accessing System Admin

1. Log in to `https://drive.cloud.example.net` via Authelia
2. Navigate to `https://drive.cloud.example.net/sys/`

You must be a Seafile **staff user** to access `/sys/`. The local `admin@example.net` account has `is_staff=1` set in the database.

### OAuth Users and `@auth.local`

Users created via OAuth (Authelia) get a virtual ID username like `ae3803b8b3d243a7a1b5c96daff63075@auth.local`. This is **expected Seafile behavior** since v11 — the UUID from Authelia's `sub` claim is used as the internal identifier, and Seafile appends `@auth.local` to make it email-shaped.

The real email is stored in the user's profile as `contact_email`. Email notifications (password reset, share links, etc.) are sent to the `contact_email`, not the `@auth.local` username.

### Deleting a User

From System Admin (`/sys/`):

1. Go to **Users**
2. Find the user (look at the `contact_email` column to identify them)
3. Click **Delete**

### Resetting Admin Access

If you lose admin access to Seafile:

1. Log in as any Authelia user that has `is_staff=1` in the `ccnet_db.EmailUser` table
2. If no user has staff access, shell into the database container (`domus deploy shell seafile-db -e prod`) and fix it directly — the root password is already in the container's environment:

```bash
mysql -uroot -p"$MYSQL_ROOT_PASSWORD" \
  -e "UPDATE ccnet_db.EmailUser SET is_staff=1 WHERE Email='<your-email>@example.net';"
```

## Immich Admin

### First-User Admin Setup

Immich does **not** use Authelia for admin privileges. The **first user to log in** to Immich automatically becomes the admin.

Since Immich is behind Authelia forward-auth, the workflow is:

1. Navigate to `https://photos.cloud.example.net`
2. Authelia authenticates you (must be in `group:admin` or `group:family`)
3. Immich creates the account from the OIDC claims
4. The first account created is automatically the **admin**

If the wrong user logs in first, you can promote another user from the Immich admin panel:

1. Go to **Administration → Users**
2. Click the user → **Make Admin**

### Admin Panel

Access via the gear icon → **Administration** in the Immich UI. From here you can:

- Manage users
- Configure storage
- Set up machine learning
- View system stats

## Deploying

```bash
domus deploy up -e prod
```

## DNS Requirements

Prod (HTTP-01): point these records to the VPS IP and keep ports 80/443 reachable.
Homelab: nothing points at a public IP — deSEC hosts the zone (DNS-01 never touches
your ports) and your LAN DNS resolves the same names to the box's private address.

```
auth.cloud.example.net
calendar.cloud.example.net
contacts.cloud.example.net
photos.cloud.example.net
drive.cloud.example.net
```

## Before First Deploy Checklist

- [ ] `domus secrets edit -e prod` — set `SMTP_PASSWORD` to your provider's app password
- [ ] `project.yaml` — set `restic.repository` to the Backblaze B2 bucket URL, then `domus env generate -e prod`
- [ ] `domus secrets edit -e prod` — set the B2 key pair (`B2_ACCOUNT_ID`, `B2_ACCOUNT_KEY`)
- [ ] Back up `.sops/prod/keys.txt` (and B2/restic credentials) out-of-band
- [ ] Add at least one user to LLDAP (via web UI, or `lldap.users` in `project.yaml` + bootstrap)
- [ ] Verify DNS records are propagating
- [ ] Verify ports 80 and 443 are open on the firewall
