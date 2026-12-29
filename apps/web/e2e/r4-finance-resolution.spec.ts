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
 let resolved=false,grantRestored=false;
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
 await page.route(`**/v1/finance/operations/discrepancies/${id}`,route=>grantRestored?
  route.fulfill({status:200,json:{discrepancy_id:id,state:"OPEN"}}):route.fulfill({status:403,json:{}}));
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
 await page.getByRole("button",{name:"Обновить очередь"}).click();
 await expect(page.getByText("Доступ к точной проверке запрещён.",{exact:false})).toBeVisible();
 await expect(page.getByLabel("Обоснование")).toHaveCount(0);
 grantRestored=true;
 await page.getByRole("button",{name:"Обновить очередь"}).click();
 await expect(page.getByText("Сервер подтвердил: расхождение ещё открыто.",{exact:false})).toBeVisible();
 await expect(page.getByLabel("Обоснование")).toHaveValue("Verified independently; reconciliation delayed");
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

test("R4 bounded continuation reaches the 101st discrepancy and preserves exact uncertain readback", async ({page}) => {
  const id = (n:number) => "00000000-0000-4000-8000-"+String(n).padStart(12,"0");
  const row = (n:number) => ({discrepancy_id:id(n),kind:"STATEMENT_MISSING",currency:"RUB",
    expected_fee_minor:1,provider_fee_minor:0,expected_gross_minor:100,provider_gross_minor:0,
    created_at:"2026-10-19T10:00:00Z",provider_instance_id:"provider",settlement_instruction_id:"instruction",evidence_refs:["statement"]});
  const first=Array.from({length:100},(_,i)=>row(i+1));
  let sent=0, queueReads=0, exactReads=0, settled=false;
  await page.route(url=>url.pathname==="/v1/finance/operations/discrepancies", route=>{
    queueReads++;
    const query=new URL(route.request().url()).searchParams;
    expect(query.get("limit")).toBe("100");
    const after=query.get("after");
    expect([null,id(100)]).toContain(after);
    if(after)expect(route.request().headers()["x-finance-identity"]).toBe(id(999));
    const items=after===id(100)?settled?[]:[row(101)]:first;
    return route.fulfill({status:200,json:{items,total_open:settled?100:101,next_cursor: after||settled?"":id(100),operator_identity_id:id(999)}});
  });
  await page.route("**/v1/finance/operations/discrepancies/*/resolutions",route=>{
    expect(route.request().url()).toContain(id(101));
    expect(route.request().headers()["x-finance-identity"]).toBe(id(999));
    sent++;
    return route.fulfill({status:503,json:{code:"FINANCE_RESOLUTION_UNAVAILABLE"}});
  });
  await page.route(`**/v1/finance/operations/discrepancies/${id(101)}`,route=>{
    exactReads++;
    expect(route.request().headers()["x-finance-identity"]).toBe(id(999));
    return route.fulfill({status:200,json:{discrepancy_id:id(101),state:settled?"RESOLVED":"OPEN"}});
  });
  await page.goto("/finance/operations");
  await expect(page.getByText("Всего открытых расхождений на момент чтения: 101. На странице: 100.")).toBeVisible();
  expect(await page.getByLabel("Расхождение",{exact:true}).locator("option").count()).toBe(101);
  await page.getByRole("button",{name:"Следующая страница"}).click();
  await expect(page.getByText("Всего открытых расхождений на момент чтения: 101. На странице: 1.")).toBeVisible();
  await page.getByLabel("Расхождение",{exact:true}).selectOption(id(101));
  await expect(page.getByRole("button",{name:"В начало очереди"})).toBeDisabled();
  await page.getByLabel("Тип решения").selectOption("OPERATIONAL_EXCEPTION_ACCEPTED");
  await page.getByLabel("Обоснование").fill("Verified independently; reconciliation delayed");
  await page.getByLabel("Ссылки на доказательства, по одной на строку").fill("ticket/paged-101");
  await page.getByRole("button",{name:"Записать решение с серверной проверкой"}).click();
  await expect(page.getByText("Сервер не подтвердил результат.",{exact:false})).toBeVisible();
  const priorQueueReads=queueReads;
  await page.getByRole("button",{name:"Обновить очередь"}).click();
  await expect(page.getByText("Сервер подтвердил: расхождение ещё открыто.",{exact:false})).toBeVisible();
  expect(queueReads).toBe(priorQueueReads);
  expect(exactReads).toBe(1);
  await expect(page.getByLabel("Обоснование")).toHaveValue("Verified independently; reconciliation delayed");
  await expect(page.getByRole("button",{name:"В начало очереди"})).toBeDisabled();
  settled=true;
  await page.getByRole("button",{name:"Обновить очередь"}).click();
  await expect(page.getByText("После выбранной позиции нет открытых расхождений.",{exact:false})).toBeVisible();
  await expect(page.getByText("Открытых расхождений нет.",{exact:true})).toHaveCount(0);
  expect(sent).toBe(1);
  expect(exactReads).toBe(2);
  await page.getByRole("button",{name:"В начало очереди"}).click();
  await expect(page.getByText("Всего открытых расхождений на момент чтения: 100. На странице: 100.")).toBeVisible();
  await expect(page.getByRole("button",{name:"Следующая страница"})).toHaveCount(0);
});

test("R4 legacy or contradictory queue metadata cannot claim a complete total or false next page", async ({page}) => {
  const id="00000000-0000-4000-8000-000000000101";
  const item={discrepancy_id:id,kind:"STATEMENT_MISSING",currency:"RUB",expected_fee_minor:1,provider_fee_minor:0,
   expected_gross_minor:100,provider_gross_minor:0,created_at:"2026-10-19T10:00:00Z",provider_instance_id:"provider",
   settlement_instruction_id:"instruction",evidence_refs:["statement"]};
  let contradictory=false;
  await page.route("**/v1/finance/operations/discrepancies?limit=100",route=>route.fulfill({status:200,
    json:contradictory?{items:[item],total_open:20,next_cursor:"",operator_identity_id:id}:{items:[item]}}));
  await page.goto("/finance/operations");
  await expect(page.getByText("Показано расхождений: 1. Полный размер очереди не подтверждён сервером.")).toBeVisible();
  await expect(page.getByRole("button",{name:"Следующая страница"})).toHaveCount(0);
  contradictory=true;
  await page.getByRole("button",{name:"Обновить очередь"}).click();
  await expect(page.getByRole("alert").filter({hasText:"Не удалось получить очередь с сервера"})).toBeVisible();
  await expect(page.getByText("Всего открытых расхождений",{exact:false})).toHaveCount(0);
});

test("R4 replacement session discards an old uncertain action and delayed exact readback", async ({page}) => {
  const id="00000000-0000-4000-8000-000000000101";
  const item={discrepancy_id:id,kind:"STATEMENT_MISSING",currency:"RUB",expected_fee_minor:1,provider_fee_minor:0,
    expected_gross_minor:100,provider_gross_minor:0,created_at:"2026-10-19T10:00:00Z",provider_instance_id:"provider",
    settlement_instruction_id:"instruction",evidence_refs:["statement"]};
  let changed=false,posts=0;
  let entered!:()=>void, release!:()=>void;
  const exactStarted=new Promise<void>(r=>entered=r), paused=new Promise<void>(r=>release=r);
  await page.route("**/v1/finance/operations/discrepancies?limit=100",r=>changed?r.fulfill({status:403,json:{}}):
    r.fulfill({status:200,json:{items:[item],total_open:1,next_cursor:"",operator_identity_id:id}}));
  await page.route("**/v1/finance/operations/discrepancies/*/resolutions",r=>{
    posts++;return r.fulfill({status:503,json:{}});
  });
  await page.route(`**/v1/finance/operations/discrepancies/${id}`,async r=>{
    entered();await paused;await r.fulfill({status:200,json:{discrepancy_id:id,state:"RESOLVED"}});
  });
  await page.goto("/finance/operations");
  await page.getByLabel("Расхождение",{exact:true}).selectOption(id);
  await page.getByLabel("Тип решения").selectOption("OPERATIONAL_EXCEPTION_ACCEPTED");
  await page.getByLabel("Обоснование").fill("Private operational draft requiring review");
  await page.getByLabel("Ссылки на доказательства, по одной на строку").fill("private-ticket");
  await page.getByRole("button",{name:"Записать решение с серверной проверкой"}).click();
  await expect(page.getByText("Сервер не подтвердил результат.",{exact:false})).toBeVisible();
  await page.getByRole("button",{name:"Обновить очередь"}).click();
  await exactStarted;
  changed=true;
  await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
  await expect(page.getByRole("alert").filter({hasText:"Доступ запрещён"})).toBeVisible();
  release();
  await expect(page.getByText("Сессия изменена.",{exact:false})).toBeVisible();
  await expect(page.getByLabel("Обоснование")).toHaveCount(0);
  await expect(page.getByText("расхождение больше не открыто",{exact:false})).toHaveCount(0);
  expect(posts).toBe(1);
});
