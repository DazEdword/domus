import os
import logging

# --- Environment ---
_env = os.environ.get("ENVIRONMENT", "production")
_is_dev = _env == "development"
_authelia_host = os.environ.get("AUTHELIA_HOSTNAME")
_seafile_host = os.environ.get("SEAFILE_SERVER_HOSTNAME")

# --- OAuth / Authelia OIDC ---
ENABLE_OAUTH = True
OAUTH_PROVIDER = "authelia"
OAUTH_ENABLE_INSECURE_TRANSPORT = False
OAUTH_CREATE_UNKNOWN_USER = True
OAUTH_ACTIVATE_USER_AFTER_CREATION = True
OAUTH_CLIENT_ID = "seafile"
OAUTH_CLIENT_SECRET = os.environ.get("OAUTH_CLIENT_SECRET")
OAUTH_REDIRECT_URL = f"https://{_seafile_host}/oauth/callback/"

OAUTH_AUTHORIZATION_URL = f"https://{_authelia_host}/api/oidc/authorization"

# Use Caddy for all endpoints (ensures correct X-Forwarded-Proto: https)
OAUTH_TOKEN_URL = f"https://{_authelia_host}/api/oidc/token"
OAUTH_USER_INFO_URL = f"https://{_authelia_host}/api/oidc/userinfo"
OAUTH_SCOPE = ["openid", "profile", "email"]
OAUTH_ATTRIBUTE_MAP = {
    "sub": (True, "uid"),
    "name": (False, "name"),
    "email": (False, "contact_email"),
}

# --- SSO settings ---
CLIENT_SSO_VIA_LOCAL_BROWSER = False

# --- Proxy ---
SECURE_PROXY_SSL_HEADER = ("HTTP_X_FORWARDED_PROTO", "https")
USE_X_FORWARDED_HOST = True

# --- App settings ---
SITE_NAME = 'Akalule Drive'
SITE_TITLE = 'Akalule Drive'
ENABLE_WIKI = False

# --- Redis Cache ---
_redis_password = os.environ.get("REDIS_PASSWORD", "")
_redis_password_file = os.environ.get("REDIS_PASSWORD_FILE", "")
if (
    not _redis_password
    and _redis_password_file
    and os.path.exists(_redis_password_file)
):
    with open(_redis_password_file) as _f:
        _redis_password = _f.read().strip()

if _redis_password:
    CACHES = {
        "default": {
            "BACKEND": "django.core.cache.backends.redis.RedisCache",
            "LOCATION": f"redis://:{_redis_password}@valkey:6379/0",
        }
    }

# --- Email ---
_smtp_host = os.environ.get("SMTP_HOST", "smtp.zoho.com")
_smtp_port = int(os.environ.get("SMTP_PORT", "587"))
_smtp_user = os.environ.get("SMTP_USER", "hello@gottabegarabi.com")
_smtp_insecure = os.environ.get("SMTP_INSECURE", "false").lower() == "true"
_smtp_password = os.environ.get("SMTP_PASSWORD", "")
_smtp_password_file = os.environ.get("SMTP_PASSWORD_FILE", "")
if not _smtp_password and _smtp_password_file and os.path.exists(_smtp_password_file):
    with open(_smtp_password_file) as _f:
        _smtp_password = _f.read().strip()

EMAIL_USE_TLS = not _smtp_insecure and _smtp_port == 587
EMAIL_USE_SSL = not _smtp_insecure and _smtp_port == 465
EMAIL_HOST = _smtp_host
EMAIL_HOST_USER = _smtp_user
EMAIL_HOST_PASSWORD = _smtp_password
EMAIL_PORT = _smtp_port
DEFAULT_FROM_EMAIL = _smtp_user
SERVER_EMAIL = _smtp_user

# --- Logging ---
DEBUG = _is_dev
if _is_dev:
    logging.getLogger().setLevel(logging.DEBUG)
    logging.getLogger("django").setLevel(logging.DEBUG)
    logging.getLogger("seahub").setLevel(logging.DEBUG)
