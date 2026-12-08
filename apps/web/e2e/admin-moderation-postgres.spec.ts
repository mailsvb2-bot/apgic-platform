import { execFileSync } from "node:child_process";
import { createHmac } from "node:crypto";
import { resolve } from "node:path";
import { expect, test } from "@playwright/test";

test.skip(process.env.APGIC_MODERATION_WEB_E2E !== "1", "requires isolated PostgreSQL and canonical API");

function totp(encoded: string): string {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = 0, value = 0;
  const bytes: number[] = [];
  for (const char of encoded) {
    const n = alphabet.indexOf(char);
    if (n < 0) throw new Error("invalid factor");
    value = (value << 5) | n;
    bits += 5;
    if (bits >= 8) { bits -= 8; bytes.push((value >>> bits) & 255); }
  }
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)));
  const hash = createHmac("sha1", Buffer.from(bytes)).update(counter).digest();
  return String((hash.readUInt32BE(hash[hash.length - 1] & 15) & 0x7fffffff) % 1000000).padStart(6, "0");
}

test("moderator can approve a real profile through UI and revoked moderator cannot read queue", async ({ browser, baseURL }) => {
  test.setTimeout(120000);
  const admin = await browser.newContext({ baseURL });
  const applicant = await browser.newContext({ baseURL });
  const adminPage = await admin.newPage();
  const applicantPage = await applicant.newPage();
  await adminPage.goto("/");
  await applicantPage.goto("/");
  const create = async (page: typeof adminPage, name: string) => page.evaluate(async (display_name) => {
    const response = await fetch("/v1/specialist/profile", {
      method: "PUT", headers: {"content-type": "application/json"},
      body: JSON.stringify({display_name, profession_code: "PSYCHOLOGIST"}),
    });
    if (!response.ok) throw new Error("profile creation failed: " + response.status);
    return response.json() as Promise<{identity_id: string; review_state: string}>;
  }, name);
  const actor = await create(adminPage, "CI moderation actor");
  const name = "CI moderation applicant " + Date.now();
  await create(applicantPage, name);
  const backend = resolve(process.cwd(), "../../backend");
  const provision = (args: string[]) => execFileSync("go", ["run", "./cmd/specialist-moderator-admin", ...args], {
    cwd: backend, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"],
  });
  const revoke = () => provision(["-identity-id", actor.identity_id, "-revoke"]);
  await adminPage.goto("/admin");
  await expect(adminPage.getByRole("region",{name:"Вход и регистрация"})).toBeVisible();
  await expect(adminPage.getByRole("navigation",{name:"Разделы управления"})).toHaveCount(0);
  expect(await adminPage.evaluate(async()=> (await fetch("/v1/admin/specialists/pending")).status)).toBe(403);
  const output = provision(["-identity-id", actor.identity_id, "-approved-by", "CI independent operator", "-approval-ref", "CI isolated acceptance"]);
  try {
    const secret = /TOTP_SECRET_BASE32=([A-Z2-7]+)/.exec(output)?.[1];
    if (!secret) throw new Error("moderator provisioning failed");
    await adminPage.reload();
    await expect(adminPage.getByRole("navigation",{name:"Разделы управления"})).toBeVisible();
    await expect(adminPage.getByRole("button",{name:"Модерация",exact:true})).toBeVisible();
    await expect(adminPage.getByRole("button",{name:"Финансы",exact:true})).toHaveCount(0);
    const card = adminPage.locator("article").filter({hasText: name});
    await expect(card).toBeVisible();
    await card.getByRole("button", {name: "Одобрить профиль"}).click();
    await expect(adminPage.getByRole("heading", {name: "Одобрение: " + name})).toBeVisible();
    await adminPage.getByLabel("Одноразовый код модератора").fill(totp(secret));
    await adminPage.getByRole("button", {name: "Подтвердить решение"}).click();
    await expect(adminPage.getByText("Решение сохранено.")).toBeVisible();
    await expect(card).toHaveCount(0);
    const state = await applicantPage.evaluate(async () => {
      const response = await fetch("/v1/specialist/profile");
      return (await response.json()).review_state;
    });
    expect(state).toBe("APPROVED");
    await applicantPage.goto("/admin");
    await expect(applicantPage.getByRole("region",{name:"Вход и регистрация"})).toBeVisible();
    await expect(applicantPage.getByRole("navigation",{name:"Разделы управления"})).toHaveCount(0);
    expect(await applicantPage.evaluate(async()=> (await fetch("/v1/admin/specialists/pending")).status)).toBe(403);
    revoke();
    await adminPage.reload();
    await expect(adminPage.getByRole("region",{name:"Вход и регистрация"})).toBeVisible();
  await expect(adminPage.getByRole("navigation",{name:"Разделы управления"})).toHaveCount(0);
  expect(await adminPage.evaluate(async()=> (await fetch("/v1/admin/specialists/pending")).status)).toBe(403);
  } finally {
    revoke();
    await admin.close();
    await applicant.close();
  }
});
