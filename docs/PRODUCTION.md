# Production Operations Guide

## Authelia Admin

Authelia is the SSO/OIDC provider for all services. User management is done via **LLDAP** (Lightweight LDAP), not YAML files.

### Adding a New User

#### 1. Access LLDAP Admin UI

LLDAP is **not** exposed publicly. Access it via SSH tunnel:

```bash
ssh -L 17170:localhost:17170 fc-admin@<server>
```

Then open `http://localhost:17170` in your browser.

#### 2. Login to LLDAP

- Username: `admin`
- Password: `akalule secrets decrypt -e <env> -y | grep LLDAP_ADMIN_PASSWORD`

#### 3. Create User via Web UI

- Go to **Users → Create User**
- Fill in username, email, display name
- Set an initial password
- Add to groups (`admin` or `family`)

#### 4. Share the temporary password

Send the temporary password to the user out-of-band. They should change it immediately via **Settings → Change Password** after logging in.

### Adding Users via Bootstrap Script (Declarative)

User/group definitions live in `deploy/configs/lldap/bootstrap/<env>/`.

```bash
# Seed users from JSON configs
docker compose exec lldap /app/bootstrap.sh
```

To add a new user, create a JSON file:

```json
// deploy/configs/lldap/bootstrap/prod/user-configs/newuser.json
{
  "id": "newuser",
  "email": "user@example.com",
  "password": "initial-password",
  "displayName": "New User",
  "groups": ["family"]
}
```

Then deploy and re-run the bootstrap script.

### Removing a User

- **Web UI**: Go to Users → Select user → Delete
- **JSON configs**: Remove the user's JSON file and re-run bootstrap (does not delete existing users)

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

1. Log in to `https://drive.gottabegarabi.com` via Authelia
2. Navigate to `https://drive.gottabegarabi.com/sys/`

You must be a Seafile **staff user** to access `/sys/`. The local `admin@gottabegarabi.com` account has `is_staff=1` set in the database.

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
2. If no user has staff access, SSH into the server and fix it directly:

```bash
ssh fc-admin@<server> -p 77
docker exec seafile-db mysql -u root -p$(cat /run/secrets/seafile_db_root_password) \
  -e "UPDATE ccnet_db.EmailUser SET is_staff=1 WHERE Email='<your-email>@gottabegarabi.com';"
```

## Immich Admin

### First-User Admin Setup

Immich does **not** use Authelia for admin privileges. The **first user to log in** to Immich automatically becomes the admin.

Since Immich is behind Authelia forward-auth, the workflow is:

1. Navigate to `https://photos.gottabegarabi.com`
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
akalule deploy up -e prod
```

## DNS Requirements

Point these records to your server IP:

```
auth.gottabegarabi.com
calendar.gottabegarabi.com
contacts.gottabegarabi.com
photos.gottabegarabi.com
drive.gottabegarabi.com
```

## Before First Deploy Checklist

- [ ] `akalule secrets edit -e prod` — set `SMTP_PASSWORD` to the Zoho app password
- [ ] `akalule secrets edit -e prod` — set `RESTIC_REPOSITORY` to the Backblaze B2 bucket URL
- [ ] Back up `.sops/prod/keys.txt` (and B2/restic credentials) out-of-band
- [ ] Add at least one user to LLDAP (via web UI or bootstrap JSON)
- [ ] Verify DNS records are propagating
- [ ] Verify ports 80 and 443 are open on the firewall
