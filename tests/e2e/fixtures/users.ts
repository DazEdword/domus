import { existsSync, readFileSync, readdirSync } from "fs";
import { join, resolve } from "path";
import { fileURLToPath } from "url";

const __dirname = fileURLToPath(new URL(".", import.meta.url));

// The user-configs are generated artifacts of the ephemeral demo instance
// (`mage demo:bootstrap` → <repo>/demo/deploy/...), not tooling-repo files.
// DOMUS_DEMO_DIR overrides the instance location exactly like the mage
// targets do, so a second concurrent instance can run its own suite.
const INSTANCE_DIR = process.env.DOMUS_DEMO_DIR
  ? resolve(process.env.DOMUS_DEMO_DIR)
  : resolve(__dirname, "../../../demo");

const BOOTSTRAP_DIR = join(INSTANCE_DIR, "deploy/configs/lldap/bootstrap/dev/user-configs");

if (!existsSync(BOOTSTRAP_DIR)) {
  throw new Error(
    `No LLDAP dev bootstrap configs at ${BOOTSTRAP_DIR} — scaffold the demo instance first: mage demo:bootstrap`,
  );
}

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
