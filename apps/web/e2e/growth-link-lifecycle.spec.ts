import { expect, test } from "@playwright/test";

const token = "g1.abc.def";
const path = "/g/" + token;
const offer = {
  id: "offer-1", topic_id: "sleep", state: "ACTIVE",
  price_minor: 200000, currency: "RUB",
};
const activeLink = {
  id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
  offer_id: offer.id, topic_id: "sleep", source: "SPECIALIST_SOURCED",
  state: "ACTIVE", expires_at: "2099-11-01T12:00:00Z", path,
};
test("professional owner resumes, reuses and revokes a signed distribution link", async ({ page }) => {
  let revoked = false;
  let issued = 0;
  await page.route("**/v1/specialist/offers", async (route) => {
    await route.fulfill({ json: { offers: [offer] } });
  });
  await page.route("**/v1/specialist/growth-report", async (route) => {
    await route.fulfill({ json: { items: [] } });
  });
  await page.route("**/v1/specialist/growth-links", async (route) => {
    if (route.request().method() === "POST") {
      issued++;
      await route.fulfill({ status: 201, json: activeLink });
      return;
    }
    await route.fulfill({
      json: { links: [revoked ? { ...activeLink, state: "REVOKED", path: "" } : activeLink] },
    });
  });
  await page.route("**/v1/specialist/growth-links/*/revoke", async (route) => {
    revoked = true;
    await route.fulfill({ json: { state: "REVOKED" } });
  });

  await page.goto("/specialist/growth");
  await expect(page.getByRole("heading", { name: "Ссылки и история" })).toBeVisible();
  await expect(page.locator(`a[href="${path}"]`)).toBeVisible();
  await page.reload();
  await expect(page.locator(`a[href="${path}"]`)).toBeVisible();

  await page.getByRole("button", { name: "Получить ссылку для предложения" }).click();
  await expect.poll(() => issued).toBe(1);
  await expect(page.locator(`a[href="${path}"]`)).toBeVisible();
  await expect(page.getByRole("button", { name: "Поделиться" })).toBeVisible();
  await page.getByRole("button", { name: "Отозвать" }).click();
  await expect(page.getByRole("region", { name: "Мои ссылки распространения" }).getByText(/^Статус: Отозвана ·/)).toBeVisible();
  await expect(page.locator(`a[href="${path}"]`)).toHaveCount(0);
  await page.reload();
  await expect(page.locator(`a[href="${path}"]`)).toHaveCount(0);
});

test("failed storage does not expose stale specialist links", async ({ page }) => {
  await page.route("**/v1/specialist/offers", async (route) => {
    await route.fulfill({ json: { offers: [offer] } });
  });
  await page.route("**/v1/specialist/growth-links", async (route) => {
    await route.fulfill({
      status: 503, json: { message_safe: "Не удалось получить проверенные ссылки." },
    });
  });
  await page.route("**/v1/specialist/growth-report", async (route) => {
    await route.fulfill({ json: { items: [] } });
  });
  await page.goto("/specialist/growth");
  await expect(page.getByRole("alert").filter({ hasText: "Не удалось получить проверенные ссылки." }).first()).toBeVisible();
  await expect(page.locator('a[href^="/g/"]')).toHaveCount(0);
});


test("confirmed Growth link survives failed immediate owner readback", async ({page}) => {
 let listFailed = false;
 let issued = 0;
 await page.route("**/v1/specialist/offers", route => route.fulfill({json:{offers:[offer]}}));
 await page.route("**/v1/specialist/growth-report", route => route.fulfill({json:{items:[]}}));
 await page.route("**/v1/specialist/growth-links", route => {
  if (route.request().method() === "POST") {
   issued++;
   listFailed = true;
   return route.fulfill({status:201,json:activeLink});
  }
  if (listFailed) return route.fulfill({status:503,json:{
   code:"GROWTH_STORAGE_FAILED",message_safe:"Повторная проверка ссылок недоступна."
  }});
  return route.fulfill({json:{links:[]}});
 });
 await page.goto("/specialist/growth");
 await expect(page.getByText("Вы ещё не создавали ссылок.")).toBeVisible();
 await page.getByRole("button",{name:"Получить ссылку для предложения"}).click();
 await expect(page.locator('a[href="/g/g1.abc.def"]')).toBeVisible();
 await expect(page.getByRole("status").filter({hasText:"Ссылка выдана сервером и доступна ниже."})).toBeVisible();
 await expect(page.getByRole("alert").filter({hasText:"Повторная проверка ссылок недоступна."})).toBeVisible();
 expect(issued).toBe(1);
});


test("R10 signed POST remains visible when successful GET lags behind new link",async({page})=>{
 let issued=0;
 await page.route("**/v1/specialist/offers",route=>route.fulfill({json:{offers:[offer]}}));
 await page.route("**/v1/specialist/growth-report",route=>route.fulfill({json:{items:[]}}));
 await page.route("**/v1/specialist/growth-links",route=>{
  if(route.request().method()==="POST"){
   issued++;
   return route.fulfill({status:201,json:activeLink});
  }
  // A replica may return HTTP 200 but not yet contain the newly issued link.
  return route.fulfill({status:200,json:{links:[]}});
 });
 await page.goto("/specialist/growth");
 await expect(page.getByText("Вы ещё не создавали ссылок.")).toBeVisible();
 await page.getByRole("button",{name:"Получить ссылку для предложения"}).click();
 await expect(page.locator('a[href="/g/g1.abc.def"]')).toBeVisible();
 await expect(page.getByRole("status").filter({hasText:"ещё отсутствует в повторно прочитанном списке"})).toBeVisible();
 expect(issued).toBe(1);
});


test("R10 revoked owner readback overrides a previously issued POST token",async({page})=>{
 let issued=0;
 await page.route("**/v1/specialist/offers",route=>route.fulfill({json:{offers:[offer]}}));
 await page.route("**/v1/specialist/growth-report",route=>route.fulfill({json:{items:[]}}));
 await page.route("**/v1/specialist/growth-links",route=>{
  if(route.request().method()==="POST"){
   issued++;
   return route.fulfill({status:201,json:activeLink});
  }
  if(issued) return route.fulfill({status:200,json:{links:[{
   ...activeLink,state:"REVOKED",path:""
  }]}});
  return route.fulfill({status:200,json:{links:[]}});
 });
 await page.goto("/specialist/growth");
 await page.getByRole("button",{name:"Получить ссылку для предложения"}).click();
 await expect(page.getByRole("status").filter({hasText:"Статус ссылки изменился при повторной проверке"})).toBeVisible();
 await expect(page.getByRole("region",{name:"Мои ссылки распространения"}).getByText(/^Статус: Отозвана ·/)).toBeVisible();
 await expect(page.locator('a[href="/g/g1.abc.def"]')).toHaveCount(0);
 expect(issued).toBe(1);
});


test("R10 confirmed revoke hides signed path despite a failed history readback",async({page})=>{
 let revokeCount=0;
 await page.route("**/v1/specialist/offers",route=>route.fulfill({json:{offers:[offer]}}));
 await page.route("**/v1/specialist/growth-report",route=>route.fulfill({json:{items:[]}}));
 await page.route("**/v1/specialist/growth-links/*/revoke",route=>{
  revokeCount++;
  return route.fulfill({status:200,json:{state:"REVOKED"}});
 });
 await page.route("**/v1/specialist/growth-links",route=>{
  if(revokeCount) return route.fulfill({status:503,json:{
   code:"GROWTH_STORAGE_FAILED",message_safe:"Повторная проверка ссылок недоступна."
  }});
  return route.fulfill({status:200,json:{links:[activeLink]}});
 });
 await page.goto("/specialist/growth");
 await expect(page.locator('a[href="/g/g1.abc.def"]')).toBeVisible();
 await page.getByRole("button",{name:"Отозвать"}).click();
 await expect(page.getByRole("status").filter({hasText:"Сервер подтвердил отзыв ссылки. Повторная проверка списка недоступна"})).toBeVisible();
 await expect(page.getByRole("region",{name:"Мои ссылки распространения"}).getByText(/^Статус: Отозвана ·/)).toBeVisible();
 await expect(page.locator('a[href="/g/g1.abc.def"]')).toHaveCount(0);
 expect(revokeCount).toBe(1);
});

test("R10 confirmed revoke does not resurrect signed path from stale GET 200",async({page})=>{
 let revokeCount=0;
 await page.route("**/v1/specialist/offers",route=>route.fulfill({json:{offers:[offer]}}));
 await page.route("**/v1/specialist/growth-report",route=>route.fulfill({json:{items:[]}}));
 await page.route("**/v1/specialist/growth-links/*/revoke",route=>{
  revokeCount++;
  return route.fulfill({status:200,json:{state:"REVOKED"}});
 });
 await page.route("**/v1/specialist/growth-links",route=>
  route.fulfill({status:200,json:{links:[activeLink]}}));
 await page.goto("/specialist/growth");
 await page.getByRole("button",{name:"Отозвать"}).click();
 await expect(page.getByRole("status").filter({hasText:"повторное чтение показывает прежнее состояние"})).toBeVisible();
 await expect(page.getByRole("region",{name:"Мои ссылки распространения"}).getByText(/^Статус: Отозвана ·/)).toBeVisible();
 await expect(page.locator('a[href="/g/g1.abc.def"]')).toHaveCount(0);
 expect(revokeCount).toBe(1);
});


test("lost issue response recovers the exact owner offer through GET, without another POST", async ({page}) => {
  let issued = 0;
  let committed = false;
  await page.route("**/v1/specialist/offers", route => route.fulfill({json:{offers:[offer]}}));
  await page.route("**/v1/specialist/growth-report", route => route.fulfill({json:{items:[]}}));
  await page.route("**/v1/specialist/growth-links", route => {
    if (route.request().method() === "POST") {
      issued++;
      committed = true;
      return route.abort("failed");
    }
    return route.fulfill({json:{links:committed?[activeLink]:[]}});
  });
  await page.goto("/specialist/growth");
  await expect(page.getByText("Вы ещё не создавали ссылок.")).toBeVisible();
  await page.getByRole("button",{name:"Получить ссылку для предложения"}).click();
  await expect(page.locator(`a[href="${path}"]`)).toHaveCount(1);
  await expect(page.getByRole("status").filter({hasText:"действующая ссылка подтверждена сервером"})).toBeVisible();
  expect(issued).toBe(1);
});

test("lost revoke response recovers exact canonical REVOKED history and removes sharing controls", async ({page}) => {
  let writes = 0;
  let committed = false;
  await page.route("**/v1/specialist/offers", route => route.fulfill({json:{offers:[offer]}}));
  await page.route("**/v1/specialist/growth-report", route => route.fulfill({json:{items:[]}}));
  await page.route("**/v1/specialist/growth-links", route => route.fulfill({json:{links:[
    committed?{...activeLink,state:"REVOKED",path:""}:activeLink
  ]}}));
  await page.route("**/v1/specialist/growth-links/*/revoke", route => {
    writes++;
    committed = true;
    return route.abort("failed");
  });
  await page.goto("/specialist/growth");
  await expect(page.locator(`a[href="${path}"]`)).toBeVisible();
  await page.getByRole("button",{name:"Отозвать"}).click();
  await expect(page.getByText(/^Статус: Отозвана ·/)).toBeVisible();
  await expect(page.locator(`a[href="${path}"]`)).toHaveCount(0);
  await expect(page.getByRole("button",{name:"Поделиться"})).toHaveCount(0);
  await expect(page.getByRole("status").filter({hasText:"сервер подтвердил, что ссылка отозвана"})).toBeVisible();
  expect(writes).toBe(1);
});

test("ambiguous revoke hides address until an ordinary GET-only recheck", async ({page}) => {
  let writes = 0;
  let reads = 0;
  await page.route("**/v1/specialist/offers", route => route.fulfill({json:{offers:[offer]}}));
  await page.route("**/v1/specialist/growth-report", route => route.fulfill({json:{items:[]}}));
  await page.route("**/v1/specialist/growth-links", route => {
    reads++;
    return route.fulfill({json:{links:[activeLink]}});
  });
  await page.route("**/v1/specialist/growth-links/*/revoke", route => {
    writes++;
    return route.abort("failed");
  });
  await page.goto("/specialist/growth");
  await expect(page.locator(`a[href="${path}"]`)).toBeVisible();
  await page.getByRole("button",{name:"Отозвать"}).click();
  await expect(page.getByRole("alert").filter({hasText:"Отзыв ссылки не подтверждён"})).toBeVisible();
  await expect(page.locator(`a[href="${path}"]`)).toHaveCount(0);
  await page.getByRole("button",{name:"Проверить состояние ссылок"}).click();
  await expect(page.locator(`a[href="${path}"]`)).toBeVisible();
  expect(reads).toBeGreaterThanOrEqual(3);
  expect(writes).toBe(1);
});


test("lost issue response does not claim confirmation from an unrelated owner offer", async ({page}) => {
  let writes = 0;
  const other = {...activeLink,id:"bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",offer_id:"offer-2",path:"/g/g1.ghi.jkl"};
  await page.route("**/v1/specialist/offers", route => route.fulfill({json:{offers:[offer]}}));
  await page.route("**/v1/specialist/growth-report", route => route.fulfill({json:{items:[]}}));
  await page.route("**/v1/specialist/growth-links", route => {
    if(route.request().method()==="POST"){writes++;return route.abort("failed");}
    return route.fulfill({json:{links:[other]}});
  });
  await page.goto("/specialist/growth");
  await expect(page.locator(`a[href="${other.path}"]`)).toBeVisible();
  await page.getByRole("button",{name:"Получить ссылку для предложения"}).click();
  await expect(page.getByRole("alert").filter({hasText:"Выдача ссылки не подтверждена"})).toBeVisible();
  await expect(page.getByRole("status").filter({hasText:"действующая ссылка подтверждена сервером"})).toHaveCount(0);
  expect(writes).toBe(1);
});
