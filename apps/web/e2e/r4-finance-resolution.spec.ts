import { test, expect } from "@playwright/test";

test("R4 operator resolves a discrepancy through authenticated UI without client-issued grants", async ({page}) => {
  const id = "00000000-0000-0000-0000-000000000101";
  let resolved = false;
  let request: Record<string, unknown> = {};
  await page.route("**/v1/finance/operations/discrepancies?limit=100", route =>
    route.fulfill({status:200, contentType:"application/json", body:JSON.stringify({items:resolved?[]:[{
      discrepancy_id:id,kind:"STATEMENT_MISSING",currency:"RUB",
      expected_fee_minor:1,provider_fee_minor:0,
      expected_gross_minor:100,provider_gross_minor:0,
      created_at:"2026-10-19T10:00:00Z",provider_instance_id:"provider",
      settlement_instruction_id:"instruction",evidence_refs:["statement"]
    }]})}));
  await page.route("**/v1/finance/operations/discrepancies/*/resolutions", async route => {
    request = route.request().postDataJSON();
    resolved = true;
    await route.fulfill({status:201,contentType:"application/json",body:"{}"});
  });
  await page.goto("/finance/operations");
  await page.getByLabel("Расхождение",{exact:true}).selectOption(id);
  await page.getByLabel("Тип решения").selectOption("OPERATIONAL_EXCEPTION_ACCEPTED");
  await page.getByLabel("Обоснование").fill("Provider discrepancy reviewed with independent evidence");
  await page.getByLabel("Ссылки на доказательства, по одной на строку").fill("ticket/finance-123");
  await page.getByRole("button",{name:"Записать решение с серверной проверкой"}).click();
  await expect(page.getByText("Открытых расхождений нет.")).toBeVisible();
  expect(request.kind).toBe("OPERATIONAL_EXCEPTION_ACCEPTED");
  expect(request.evidence_refs).toEqual(["ticket/finance-123"]);
  expect(typeof request.idempotency_key).toBe("string");
  expect("operator_id" in request).toBe(false);
  expect("audit_ref" in request).toBe(false);
});


test("R4 unknown network outcome freezes decision and retries the identical key and payload",async({page})=>{
 const id="00000000-0000-0000-0000-000000000101";
 let resolved=false;
 const requests:Record<string,unknown>[]=[];
 await page.route("**/v1/finance/operations/discrepancies?limit=100",route=>route.fulfill({
  status:200,json:{items:resolved?[]:[{
   discrepancy_id:id,kind:"STATEMENT_MISSING",currency:"RUB",
   expected_fee_minor:1,provider_fee_minor:0,
   expected_gross_minor:100,provider_gross_minor:0,
   created_at:"2026-10-19T10:00:00Z",provider_instance_id:"provider",
   settlement_instruction_id:"instruction",evidence_refs:["statement"]
  }]}
 }));
 await page.route("**/v1/finance/operations/discrepancies/*/resolutions",async route=>{
  requests.push(route.request().postDataJSON() as Record<string,unknown>);
  if(requests.length===1) return route.abort("failed");
  resolved=true;
  return route.fulfill({status:201,json:{}});
 });
 await page.goto("/finance/operations");
 await page.getByLabel("Расхождение",{exact:true}).selectOption(id);
 await page.getByLabel("Тип решения").selectOption("OPERATIONAL_EXCEPTION_ACCEPTED");
 await page.getByLabel("Обоснование").fill("Verified independently; reconciliation delayed");
 await page.getByLabel("Ссылки на доказательства, по одной на строку").fill("ticket/finance-123");
 await page.getByRole("button",{name:"Записать решение с серверной проверкой"}).click();
 await expect(page.getByRole("status").filter({hasText:"Сетевой результат неизвестен."})).toBeVisible();
 await expect(page.getByLabel("Тип решения")).toBeDisabled();
 await expect(page.getByLabel("Обоснование")).toBeDisabled();
 await expect(page.getByLabel("Расхождение",{exact:true})).toBeDisabled();
 await page.getByRole("button",{name:"Записать решение с серверной проверкой"}).click();
 await expect(page.getByText("Открытых расхождений нет.")).toBeVisible();
 expect(requests).toHaveLength(2);
 expect(requests[1]).toEqual(requests[0]);
});


test("R4 confirmed economic decision never claims queue refresh when its readback fails", async ({page}) => {
 const id="00000000-0000-0000-0000-000000000101";
 let saved=false;
 let calls=0;
 await page.route("**/v1/finance/operations/discrepancies?limit=100",route=>{
  calls++;
  if(saved) return route.fulfill({status:503,json:{code:"FINANCE_DISCREPANCIES_UNAVAILABLE"}});
  return route.fulfill({status:200,json:{items:[{
   discrepancy_id:id,kind:"STATEMENT_MISSING",currency:"RUB",
   expected_fee_minor:1,provider_fee_minor:0,expected_gross_minor:100,provider_gross_minor:0,
   created_at:"2026-10-19T10:00:00Z",provider_instance_id:"provider",
   settlement_instruction_id:"instruction",evidence_refs:["statement"]
  }]}});
 });
 await page.route("**/v1/finance/operations/discrepancies/*/resolutions",route=>{
  saved=true;
  return route.fulfill({status:201,json:{resolution_id:"confirmed",replayed:false}});
 });
 await page.goto("/finance/operations");
 await page.getByLabel("Расхождение",{exact:true}).selectOption(id);
 await page.getByLabel("Тип решения").selectOption("OPERATIONAL_EXCEPTION_ACCEPTED");
 await page.getByLabel("Обоснование").fill("Provider correction approved with audit evidence");
 await page.getByLabel("Ссылки на доказательства, по одной на строку").fill("audit/finance-001");
 await page.getByRole("button",{name:"Записать решение с серверной проверкой"}).click();
 await expect(page.getByRole("alert").filter({hasText:"Не удалось получить очередь с сервера"})).toBeVisible();
 await expect(page.getByRole("status").filter({hasText:"Сервер подтвердил запись решения, но повторная проверка очереди недоступна"})).toBeVisible();
 await expect(page.getByText("Решение записано сервером; очередь обновлена.")).toHaveCount(0);
 expect(calls).toBeGreaterThanOrEqual(2);
});


test("R4 uncertainty uses an exact readback, never absence from a bounded queue",async({page})=>{
 const id="00000000-0000-0000-0000-000000000101";
 let missing=false;
 let sent=0, queueReads=0, exactReads=0;
 let proof:"OPEN"|"RESOLVED"|"MISSING"|"WRONG_ID"="OPEN";
 await page.route("**/v1/finance/operations/discrepancies?limit=100",route=>{
  queueReads++;
  return route.fulfill({status:200,json:{items:missing?[]:[{
   discrepancy_id:id,kind:"STATEMENT_MISSING",currency:"RUB",
   expected_fee_minor:1,provider_fee_minor:0,expected_gross_minor:100,provider_gross_minor:0,
   created_at:"2026-10-19T10:00:00Z",provider_instance_id:"provider",
   settlement_instruction_id:"instruction",evidence_refs:["statement"]
  }]}});
 });
 await page.route(`**/v1/finance/operations/discrepancies/${id}`,route=>{
  exactReads++;
  if(proof==="MISSING") return route.fulfill({status:404,json:{code:"FINANCE_DISCREPANCY_NOT_FOUND"}});
  return route.fulfill({status:200,json:{discrepancy_id:proof==="WRONG_ID"?"other":id,state:proof==="WRONG_ID"?"RESOLVED":proof}});
 });
 await page.route("**/v1/finance/operations/discrepancies/*/resolutions",route=>{
  sent++;
  // The financial append may have committed before the gateway saw an error.
  return route.fulfill({status:503,json:{code:"FINANCE_RESOLUTION_UNAVAILABLE"}});
 });
 await page.goto("/finance/operations");
 await page.getByLabel("Расхождение",{exact:true}).selectOption(id);
 await page.getByLabel("Тип решения").selectOption("OPERATIONAL_EXCEPTION_ACCEPTED");
 await page.getByLabel("Обоснование").fill("Verified independently; reconciliation delayed");
 await page.getByLabel("Ссылки на доказательства, по одной на строку").fill("ticket/finance-123");
 await page.getByRole("button",{name:"Записать решение с серверной проверкой"}).click();
 await expect(page.getByRole("status").filter({hasText:"Сервер не подтвердил результат"})).toBeVisible();
 await expect(page.getByLabel("Расхождение",{exact:true})).toBeDisabled();
 // The ordinary queue no longer contains the row, e.g. after a page changed.
 // Exact OPEN must keep the original action frozen and available for replay.
 const initialQueueReads=queueReads;
 missing=true;
 await page.getByRole("button",{name:"Обновить очередь"}).click();
 await expect(page.getByText("Сервер подтвердил: расхождение ещё открыто.",{exact:false})).toBeVisible();
 await expect(page.getByLabel("Расхождение",{exact:true})).toBeDisabled();
 await expect(page.getByLabel("Обоснование")).toHaveValue("Verified independently; reconciliation delayed");
 expect(queueReads).toBe(initialQueueReads);
 for (const invalid of ["MISSING","WRONG_ID"] as const) {
  proof=invalid;
  const previousExactReads=exactReads;
  await page.getByRole("button",{name:"Обновить очередь"}).click();
  await expect.poll(()=>exactReads).toBe(previousExactReads+1);
  await expect(page.getByRole("button",{name:"Обновить очередь"})).toBeEnabled();
  await expect(page.getByText("Точный статус не подтверждён сервером.",{exact:false})).toBeVisible();
  await expect(page.getByLabel("Расхождение",{exact:true})).toBeDisabled();
 }
 proof="RESOLVED";
 await page.getByRole("button",{name:"Обновить очередь"}).click();
 await expect(page.getByRole("status").filter({hasText:"расхождение больше не открыто"})).toBeVisible();
 await expect(page.getByText("Открытых расхождений нет.")).toBeVisible();
 expect(sent).toBe(1);
 expect(exactReads).toBe(4);
 expect(queueReads).toBe(initialQueueReads+1);
});
