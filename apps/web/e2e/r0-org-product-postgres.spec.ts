import { mkdirSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "@playwright/test";

type Direction = {
  id: string;
  organization_id: string;
  name: string;
  direction_type: string;
  status: "ACTIVE" | "ARCHIVED";
};

type Organization = {
  id: string;
  name: string;
  status: string;
  directions: Direction[];
};

type Product = {
  id: string;
  name: string;
  status: "DRAFT" | "PUBLISHED";
  owner_type: string;
  owner_id: string;
  commercial_owner_ref: string;
  author_refs: string[];
  revenue_beneficiary_ref: string;
  organization_direction_id: string;
};

test.skip(
  process.env.APGIC_ORG_PROD_WEB_E2E !== "1",
  "real Organization/Product PostgreSQL-backed browser proof runs only in the dedicated CI gate",
);

test("WEB organization product lifecycle persists through real API and PostgreSQL", async ({ page }) => {
  const candidateSHA = process.env.APGIC_CANDIDATE_SHA ?? "local";
  const suffix = candidateSHA.slice(0, 12);
  const organizationName = `R0 WEB Organization ${suffix}`;
  const directionName = `R0 Service ${suffix}`;
  const productName = `R0 Product ${suffix}`;

  await page.goto("/organization");
  await expect(page.getByRole("heading", { level: 1, name: /Управляйте организацией/ })).toBeVisible();

  await page.getByLabel("Название организации").fill(organizationName);
  await page.getByRole("button", { name: "Создать организацию" }).click();
  await expect(page.getByRole("heading", { name: organizationName })).toBeVisible();
  await expect(page.getByRole("status")).toContainText("активный владелец");

  const organizations = await page.evaluate(async () => {
    const response = await fetch("/v1/organizations", { cache: "no-store" });
    if (!response.ok) {
      throw new Error(`organization list failed: ${response.status} ${await response.text()}`);
    }
    return response.json() as Promise<{ organizations: Organization[] }>;
  });
  const organization = organizations.organizations.find((item) => item.name === organizationName);
  expect(organization?.id).toBeTruthy();
  if (!organization) throw new Error("created organization missing from canonical list");

  await page.getByLabel("Название направления").fill(directionName);
  await page.getByLabel("Тип направления").selectOption("SERVICE");
  await page.getByRole("button", { name: "Добавить направление" }).click();
  await expect(
    page.locator(".organization-directions li").filter({ hasText: directionName }).filter({ hasText: "SERVICE · ACTIVE" }),
  ).toHaveCount(1);

  const organizationAfterDirection = await page.evaluate(async (organizationID) => {
    const response = await fetch(`/v1/organizations/${organizationID}`, { cache: "no-store" });
    if (!response.ok) {
      throw new Error(`organization read failed: ${response.status} ${await response.text()}`);
    }
    return response.json() as Promise<Organization>;
  }, organization.id);
  const direction = organizationAfterDirection.directions.find((item) => item.name === directionName);
  expect(direction?.status).toBe("ACTIVE");
  if (!direction) throw new Error("created direction missing from canonical organization");

  const commercialOwnerRef = `organization/${organization.id}`;
  const authorRef = `identity/web-author-${suffix}`;
  const revenueBeneficiaryRef = `identity/web-beneficiary-${suffix}`;

  await page.getByLabel("Название продукта").fill(productName);
  await page.getByLabel("Направление продукта").selectOption(direction.id);
  await page.getByLabel("Коммерческий владелец").fill(commercialOwnerRef);
  await page.getByLabel("Авторы").fill(authorRef);
  await page.getByLabel("Получатель выручки").fill(revenueBeneficiaryRef);
  await page.getByRole("button", { name: "Создать черновик продукта" }).click();
  // A click is not a committed write. Wait for the real server receipt and
  // rendered draft before reading the independently persisted canonical list.
  await expect(page.getByRole("status")).toContainText(`Продукт «${productName}» создан как черновик.`);
  await expect(page.locator(".organization-products li").filter({ hasText: productName })).toContainText("DRAFT");

  const draftProducts = await page.evaluate(async (organizationID) => {
    const response = await fetch(`/v1/organizations/${organizationID}/products`, { cache: "no-store" });
    if (!response.ok) {
      throw new Error(`product list failed: ${response.status} ${await response.text()}`);
    }
    return response.json() as Promise<{ products: Product[] }>;
  }, organization.id);
  const draft = draftProducts.products.find((item) => item.name === productName);
  expect(draft?.status).toBe("DRAFT");
  expect(draft?.owner_type).toBe("ORGANIZATION");
  expect(draft?.owner_id).toBe(organization.id);
  expect(draft?.commercial_owner_ref).toBe(commercialOwnerRef);
  expect(draft?.author_refs).toEqual([authorRef]);
  expect(draft?.revenue_beneficiary_ref).toBe(revenueBeneficiaryRef);
  expect(draft?.organization_direction_id).toBe(direction.id);
  if (!draft) throw new Error("created product missing from canonical product list");

  await page.getByRole("button", { name: "Опубликовать" }).click();
  await expect(page.getByRole("status")).toContainText("опубликован");

  const publishedProducts = await page.evaluate(async (organizationID) => {
    const response = await fetch(`/v1/organizations/${organizationID}/products`, { cache: "no-store" });
    if (!response.ok) {
      throw new Error(`published product list failed: ${response.status} ${await response.text()}`);
    }
    return response.json() as Promise<{ products: Product[] }>;
  }, organization.id);
  const published = publishedProducts.products.find((item) => item.id === draft.id);
  expect(published?.status).toBe("PUBLISHED");
  expect(published?.commercial_owner_ref).toBe(commercialOwnerRef);
  expect(published?.author_refs).toEqual([authorRef]);
  expect(published?.revenue_beneficiary_ref).toBe(revenueBeneficiaryRef);

  await page.getByRole("button", { name: "Архивировать" }).click();
  await expect(page.getByText("SERVICE · ARCHIVED")).toBeVisible();
  await expect(page.getByRole("status")).toContainText("История сохранена");

  const archivedOrganization = await page.evaluate(async (organizationID) => {
    const response = await fetch(`/v1/organizations/${organizationID}`, { cache: "no-store" });
    if (!response.ok) {
      throw new Error(`archived organization read failed: ${response.status} ${await response.text()}`);
    }
    return response.json() as Promise<Organization>;
  }, organization.id);
  expect(archivedOrganization.directions.find((item) => item.id === direction.id)?.status).toBe("ARCHIVED");

  const productsAfterArchive = await page.evaluate(async (organizationID) => {
    const response = await fetch(`/v1/organizations/${organizationID}/products`, { cache: "no-store" });
    if (!response.ok) {
      throw new Error(`post-archive product list failed: ${response.status} ${await response.text()}`);
    }
    return response.json() as Promise<{ products: Product[] }>;
  }, organization.id);
  expect(productsAfterArchive.products.find((item) => item.id === draft.id)?.status).toBe("PUBLISHED");

  await page.reload();
  await expect(page.getByRole("heading", { name: organizationName })).toBeVisible();
  await expect(page.getByText("SERVICE · ARCHIVED")).toBeVisible();
  const reloadedProduct = page.locator(".organization-products li").filter({ hasText: productName });
  await expect(reloadedProduct).toHaveCount(1);
  await expect(reloadedProduct).toContainText("PUBLISHED");
  await expect(reloadedProduct).toContainText(`Коммерческий владелец: ${commercialOwnerRef}`);
  await expect(reloadedProduct).toContainText(`Авторы: ${authorRef}`);
  await expect(reloadedProduct).toContainText(`Получатель выручки: ${revenueBeneficiaryRef}`);

  const evidenceDir = resolve(process.cwd(), "../../evidence");
  mkdirSync(evidenceDir, { recursive: true });
  writeFileSync(
    resolve(evidenceDir, "r0-org-product-web-e2e.json"),
    JSON.stringify(
      {
        schema_version: "r0-org-product-web-e2e-v1",
        evidence_type: "WEB_ORGANIZATION_PRODUCT_E2E",
        candidate_sha: candidateSHA,
        surface: "WEB",
        browser_through_next_proxy: true,
        postgres_backed_api: true,
        organization_created: true,
        generic_direction_created: true,
        explicit_product_ownership_roles_persisted: true,
        product_published: true,
        direction_archived_without_losing_product: true,
        persisted_after_browser_reload: true,
        organization_id: organization.id,
        direction_id: direction.id,
        product_id: draft.id,
        production_evidence: false,
      },
      null,
      2,
    ) + "\n",
    "utf8",
  );
});

test("WEB organization workspace keeps draft receipts and reads in the selected organization", async ({ page }) => {
  await page.goto("/");
  const [first, second] = await page.evaluate(async () => {
    async function post<T>(path: string, payload: unknown): Promise<T> {
      const response = await fetch(path, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify(payload),
      });
      if (!response.ok) throw new Error(`fixture failed: ${response.status} ${await response.text()}`);
      return response.json();
    }
    const result = [];
    for (const suffix of ["A", "B"]) {
      const organization = await post<Organization>("/v1/organizations", { name: `Scoped Workspace ${suffix}` });
      const updated = await post<Organization>(`/v1/organizations/${organization.id}/directions`, {
        name: `Direction ${suffix}`, direction_type: "SERVICE",
      });
      const direction = updated.directions[0];
      if (!direction) throw new Error("direction fixture missing");
      const product = await post<Product>(`/v1/organizations/${organization.id}/products`, {
        name: `Existing Product ${suffix}`,
        direction_id: direction.id,
        commercial_owner_ref: `organization/${organization.id}`,
        author_refs: [`identity/scoped-author-${suffix}`],
        revenue_beneficiary_ref: `identity/scoped-beneficiary-${suffix}`,
      });
      result.push({ organization: updated, direction, product });
    }
    return result;
  });

  await page.goto("/organization");
  const selector = page.getByLabel("Текущая организация");
  await expect(selector).toBeEnabled();
  await selector.selectOption(first.organization.id);
  const rows = page.locator(".organization-products li");
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toContainText(first.product.name);

  await page.getByLabel("Название продукта").fill("Confirmed Product A");
  await page.getByLabel("Направление продукта").selectOption(first.direction.id);
  await page.getByLabel("Коммерческий владелец").fill(`organization/${first.organization.id}`);
  await page.getByLabel("Авторы").fill("identity/new-author-A");
  await page.getByLabel("Получатель выручки").fill("identity/new-beneficiary-A");

  // Delay forwarding the real POST; neither a different organization nor a
  // second mutation may be selected before the server acknowledges this draft.
  const firstPath = `**/v1/organizations/${first.organization.id}/products/workspace-v1`;
  let releasePost!: () => void;
  const postBarrier = new Promise<void>((resolve) => { releasePost = resolve; });
  await page.route(firstPath, async (route) => {
    if (route.request().method() === "POST") await postBarrier;
    await route.continue();
  });
  const postRequested = page.waitForRequest((request) =>
    request.method() === "POST" && request.url().endsWith(`/v1/organizations/${first.organization.id}/products/workspace-v1`));
  try {
    await page.getByRole("button", { name: "Создать черновик продукта" }).click();
    await postRequested;
    await expect(selector).toBeDisabled();
    await expect(page.getByRole("button", { name: "Создать черновик продукта" })).toBeDisabled();
    await expect(rows.filter({ hasText: "Confirmed Product A" })).toHaveCount(0);
  } finally {
    releasePost();
    await page.unrouteAll({ behavior: "wait" });
  }
  await expect(page.getByRole("status")).toContainText("Продукт «Confirmed Product A» создан как черновик.");
  await expect(rows.filter({ hasText: "Confirmed Product A" })).toContainText("DRAFT");

  // Leave scope-specific input values in A before opening B.
  await page.getByLabel("Название продукта").fill("Unsaved A");
  await page.getByLabel("Название направления").fill("Unsaved Direction A");
  await page.getByLabel("Авторы").fill("identity/unsaved-author-A");
  await page.getByLabel("Получатель выручки").fill("identity/unsaved-beneficiary-A");

  const secondPath = `**/v1/organizations/${second.organization.id}/products/workspace-v1`;
  let releaseRead!: () => void;
  const readBarrier = new Promise<void>((resolve) => { releaseRead = resolve; });
  await page.route(secondPath, async (route) => {
    if (route.request().method() === "GET") await readBarrier;
    await route.continue();
  });
  const readRequested = page.waitForRequest((request) =>
    request.method() === "GET" && request.url().endsWith(`/v1/organizations/${second.organization.id}/products/workspace-v1`));
  try {
    await selector.selectOption(second.organization.id);
    await readRequested;
    await expect(selector).toBeDisabled();
    await expect(page.getByRole("button", { name: "Создать черновик продукта" })).toBeDisabled();
    await expect(rows).toHaveCount(0);
    await expect(page.getByLabel("Название продукта")).toHaveValue("");
    await expect(page.getByLabel("Название направления")).toHaveValue("");
    await expect(page.getByLabel("Авторы")).toHaveValue("");
    await expect(page.getByLabel("Получатель выручки")).toHaveValue("");
    await expect(page.getByLabel("Коммерческий владелец")).toHaveValue(`organization/${second.organization.id}`);
  } finally {
    releaseRead();
    await page.unrouteAll({ behavior: "wait" });
  }

  await expect(selector).toBeEnabled();
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toContainText(second.product.name);
  await expect(rows.filter({ hasText: "Confirmed Product A" })).toHaveCount(0);
  await selector.selectOption(first.organization.id);
  await expect(rows).toHaveCount(2);
  await expect(rows.filter({ hasText: "Confirmed Product A" })).toContainText("identity/new-beneficiary-A");

  // A transient transport failure is not an authoritative empty inventory.
  // Recovery repeats a real signed read, never displays the previous scope.
  await page.route(secondPath, (route) => route.abort("connectionreset"), { times: 1 });
  await selector.selectOption(second.organization.id);
  await expect(page.getByRole("status")).toContainText("Продукты пока не удалось загрузить.");
  await expect(page.getByText("Список продуктов не подтверждён.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Создать черновик продукта" })).toBeDisabled();
  await expect(rows).toHaveCount(0);
  await page.getByRole("button", { name: "Повторить загрузку продуктов" }).click();
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toContainText(second.product.name);

  // The actual signed API must still return exactly the two distinct stores.
  const stores = await page.evaluate(async ({ firstID, secondID }) => {
    async function read(id: string): Promise<Product[]> {
      const response = await fetch(`/v1/organizations/${id}/products`, { cache: "no-store" });
      if (!response.ok) throw new Error(`product read failed: ${response.status}`);
      return (await response.json()).products;
    }
    return { first: await read(firstID), second: await read(secondID) };
  }, { firstID: first.organization.id, secondID: second.organization.id });
  expect(stores.first.map((product) => product.name).sort()).toEqual(["Confirmed Product A", first.product.name].sort());
  expect(stores.first.every((product) => product.owner_id === first.organization.id)).toBe(true);
  expect(stores.second.map((product) => product.id)).toEqual([second.product.id]);
  expect(stores.second[0]?.owner_id).toBe(second.organization.id);
});
