import { readFileSync, readdirSync } from "fs";
import { join, resolve } from "path";
import { fileURLToPath } from "url";

const __dirname = fileURLToPath(new URL(".", import.meta.url));

const BOOTSTRAP_DIR = resolve(
  join(__dirname, "../../../deploy/configs/lldap/bootstrap/dev/user-configs"),
);

export interface TestUser {
  username: string;
  email: string;
  password: string;
  displayName: string;
  groups: string[];
}

function loadUsers(dir: string): Record<string, TestUser> {
  const users: Record<string, TestUser> = {};
  const files = readdirSync(dir).filter((f) => f.endsWith(".json"));

  for (const file of files) {
    const raw = JSON.parse(readFileSync(join(dir, file), "utf-8"));
    const key = file.replace(".json", "");
    users[key] = {
      username: raw.id,
      email: raw.email,
      password: raw.password,
      displayName: raw.displayName,
      groups: raw.groups || [],
    };
  }

  return users;
}

export const TEST_USERS = loadUsers(BOOTSTRAP_DIR);
export const DEFAULT_TEST_USER = TEST_USERS["playwright-bot"];
export const FC_ADMIN = TEST_USERS["fc-admin"];
