export const SERVICE_URLS = {
  authelia: "https://auth.dev.home",
  radicale: "https://calendar.dev.home",
  contacts: "https://contacts.dev.home",
  immich: "https://photos.dev.home",
  seafile: "https://drive.dev.home",
  affine: "https://wiki.dev.home",
  firefly: "https://accounting.dev.home",
  kitchenowl: "https://shopping.dev.home",
  vaultwarden: "https://passwords.dev.home",
  lldap: "http://localhost:17170",
} as const;

export type ServiceName = keyof typeof SERVICE_URLS;
