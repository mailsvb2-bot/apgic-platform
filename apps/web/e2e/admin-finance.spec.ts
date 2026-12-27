import {expect,test} from "@playwright/test";

test("admin financial history uses owner API and separates currencies",async({page})=>{
 await page.route("**/v1/admin/overview",route=>route.fulfill({json:{users:2}}));
 await page.route("**/v1/admin/records/**",route=>route.fulfill({json:{items:[],next_cursor:""}}));
 await page.route("**/v1/admin/finance?*",route=>{
  const days=Number(new URL(route.request().url()).searchParams.get("days"));
  const c=(currency:string,amount:string)=>({currency,captured_minor:amount,refunded_minor:"0",net_capture_minor:amount,instructed_fee_minor:"0",captures:1,refunds:0,pending_payments:0,ambiguous_payments:0,pending_payment_minor:"0",pending_refunds:0,ambiguous_refunds:0,pending_refund_minor:"0",series:[{day:"2026-12-01",captured_minor:amount,refunded_minor:"0",instructed_fee_minor:"0"}]});
  return route.fulfill({json:{days,timezone:"UTC",observed_at:"2026-12-01T10:00:00Z",currencies:[c("RUB","12345"),c("JPY","321")],reconciliation:{runs:2,matched_results:days===7?0:1,mismatch_results:1,...(days!==90?{needs_recheck:2}:{}),open_discrepancies:1}}});
 });
 await page.goto("/admin");
 await page.getByRole("button",{name:"Финансы",exact:true}).click();
 const panel=page.getByRole("region",{name:"Финансовая аналитика"});
 await expect(panel).toBeVisible();
 const recheck=panel.getByText("Выплаты на перепроверку",{exact:true}).locator("..").locator("dd");
 await expect(recheck).toHaveText("2");
 const matched=panel.getByText("Актуальные совпадения за период",{exact:true}).locator("..").locator("dd");
 await expect(matched).toHaveText("1");
 await panel.getByLabel("Период").selectOption("7");
 await expect(matched).toHaveText("0");
 await expect(recheck).toHaveText("2");
 await expect(panel.getByText("123,45 RUB",{exact:true}).first()).toBeVisible();
 await panel.getByLabel("Валюта").selectOption("JPY");
 await expect(panel.getByText("321 JPY",{exact:true}).first()).toBeVisible();
 await expect(panel.getByText("123,45 RUB",{exact:true})).toHaveCount(0);
 const request=page.waitForRequest(r=>r.url().includes("/v1/admin/finance?days=90"));
 await panel.getByLabel("Период").selectOption("90");
 await request;
 // A mixed rollout with an older backend does not claim zero outstanding cases.
 await expect(recheck).toHaveText("—");
});

test("operator sees unconfirmed payout reasons, no resubmission, and loses access on revocation",async({page})=>{
 await page.route("**/v1/admin/overview",route=>route.fulfill({json:{users:2}}));
 await page.route("**/v1/admin/records/**",route=>route.fulfill({json:{items:[],next_cursor:""}}));
 let mode:"pending"|"empty"|"forbidden"="pending";
 await page.route("**/v1/admin/operations",route=>{
  if(mode==="forbidden")return route.fulfill({status:403,json:{}});
  const items=mode==="empty"?[]:[
   {instruction_id:"i-await",order_id:"o-await",amount_minor:"18000",currency:"RUB",status:"INSTRUCTED",reason:"PAYOUT_BANK_READBACK_PENDING",reconciliation:"NOT_RECONCILED",dispatch_status:"GATEWAY_RECEIPT_CONFIRMED",dispatch_attempts:1,bank_observation:{payment_id:"789111",order_id:"outgoing-order-1",deal_id:"456111",init_status:"CHECKED",init_reported_at:"2026-12-01T10:00:00Z"}},
   {instruction_id:"i-block",order_id:"o-block",amount_minor:"9000",currency:"RUB",status:"BLOCKED",reason:"PAYOUT_PROVIDER_ELIGIBILITY_REVOKED",reconciliation:"NOT_RECONCILED",dispatch_status:"DELIVERY_RECEIPT_MISSING",dispatch_attempts:2},
   {instruction_id:"i-preauth",order_id:"o-preauth",amount_minor:"4500",currency:"RUB",status:"BLOCKED",reason:"PAYOUT_SETTLEMENT_EVIDENCE_MISSING",reconciliation:"NOT_RECONCILED",dispatch_status:"AUTHORIZATION_BLOCKED",dispatch_attempts:0},
   {instruction_id:"i-conflict",order_id:"o-conflict",amount_minor:"7000",currency:"RUB",status:"BLOCKED",reason:"PAYOUT_BANK_FINAL_STATUS_CONFLICT",reconciliation:"NOT_RECONCILED",dispatch_status:"GATEWAY_RECEIPT_CONFIRMED",dispatch_attempts:1,bank_observation:{payment_id:"789222",order_id:"outgoing-order-2",deal_id:"456222",init_status:"CHECKED",init_reported_at:"2026-12-01T10:00:00Z",completed_reported_at:"2026-12-01T10:02:00Z",rejected_reported_at:"2026-12-01T10:04:00Z"}},
  ];
  return route.fulfill({json:{database:"RESPONDING",observed_at:"2026-12-01T10:00:00Z",workers:[],counts:{},payout_review_queue:{observed_candidates:items.length,items}}});
 });
 await page.goto("/admin");
 await page.getByRole("button",{name:"Мониторинг",exact:true}).click();
 const queue=page.getByRole("region",{name:"Выплаты, требующие сверки"});
 await expect(queue.getByText("Ожидает подтверждения провайдера")).toBeVisible();
 await expect(queue.getByText("PAYOUT_PROVIDER_ELIGIBILITY_REVOKED")).toBeVisible();
 const preauth=queue.getByRole("row").filter({hasText:"i-preauth"});
 await expect(preauth.getByText("Выплата не разрешена: поручение не отправлено")).toBeVisible();
 await expect(preauth.getByText("Нет подтверждения расчёта от провайдера")).toBeVisible();
 await expect(preauth.getByText("Попыток: 0")).toBeVisible();
 await expect(preauth.getByText("Исходящий PaymentID не подтверждён")).toBeVisible();
 const conflict=queue.getByRole("row").filter({hasText:"i-conflict"});
 await expect(conflict.getByText("Противоречивые финальные статусы банка; проверить исходные банковские сведения")).toBeVisible();
 await expect(conflict.getByText("NOT_RECONCILED",{exact:true})).toBeVisible();
 await expect(conflict.getByText("Квитанция внутреннего шлюза подтверждена")).toBeVisible();
 await expect(conflict.getByText("789222",{exact:true})).toBeVisible();
 await expect(conflict.getByText("Наблюдение GetState: COMPLETED",{exact:false})).toBeVisible();
 await expect(conflict.getByText("Наблюдение GetState: REJECTED",{exact:false})).toBeVisible();
 await expect(conflict.getByText("Два противоречивых наблюдения; выплата не подтверждена")).toBeVisible();
 const pending=queue.getByRole("row").filter({hasText:"i-await"});
 await expect(pending.getByText("18000 RUB")).toBeVisible();
 await expect(pending.getByText("789111",{exact:true})).toBeVisible();
 await expect(pending.getByText("Финальный GetState ещё не получен")).toBeVisible();
 await expect(queue.getByRole("row").filter({hasText:"i-block"}).getByText("Исходящий PaymentID не подтверждён")).toBeVisible();
 await expect(pending.getByText("Квитанция внутреннего шлюза подтверждена")).toBeVisible();
 await expect(queue.getByText("Доставка отмечена, но квитанция отсутствует")).toBeVisible();
 await expect(queue.getByText("Попыток: 2")).toBeVisible();
 await expect(queue.getByText("Квитанция внутреннего шлюза не подтверждает выплату банком.",{exact:false})).toBeVisible();
 await expect(queue.getByRole("button")).toHaveCount(0);
 mode="empty";
 await page.getByRole("button",{name:"Обновить мониторинг"}).click();
 await expect(queue.getByText("Нет записей для показа.",{exact:false})).toBeVisible();
 await expect(queue.getByText("i-await")).toHaveCount(0);
 await expect(queue.getByText("789111",{exact:true})).toHaveCount(0);
 mode="forbidden";
 await page.getByRole("button",{name:"Обновить мониторинг"}).click();
 await expect(page.getByRole("alert").filter({hasText:"Нет полномочий."})).toBeVisible();
 await expect(queue).toHaveCount(0);
});

test("operator can review later payouts without resubmitting them",async({page})=>{
 await page.route("**/v1/admin/overview",route=>route.fulfill({json:{users:2}}));
 await page.route("**/v1/admin/records/**",route=>route.fulfill({json:{items:[],next_cursor:""}}));
 const cursor="00000000-0000-0000-0000-00000000f001";
 await page.route("**/v1/admin/operations**",route=>{
  const after=new URL(route.request().url()).searchParams.get("payout_after");
  const items=after?[{instruction_id:"later",order_id:"later-order",amount_minor:"9000",currency:"RUB",status:"BLOCKED",reason:"PAYOUT_PROVIDER_REJECTED",reconciliation:"NOT_RECONCILED"}]:[{instruction_id:cursor,order_id:"first-order",amount_minor:"18000",currency:"RUB",status:"INSTRUCTED",reason:"PAYOUT_INSTRUCTION_READY",reconciliation:"NOT_RECONCILED"}];
  return route.fulfill({json:{database:"RESPONDING",observed_at:"2026-12-01T10:00:00Z",workers:[],counts:{},payout_review_queue:{observed_candidates:after?1:21,items,next_cursor:after?"":cursor}}});
 });
 await page.goto("/admin");
 await page.getByRole("button",{name:"Мониторинг",exact:true}).click();
 const queue=page.getByRole("region",{name:"Выплаты, требующие сверки"});
 await expect(queue.getByText("first-order",{exact:true})).toBeVisible();
 await queue.getByRole("button",{name:"Следующая страница выплат"}).click();
 await expect(queue.getByText("later-order",{exact:true})).toBeVisible();
 await expect(queue.getByText("first-order",{exact:true})).toHaveCount(0);
 await expect(queue.getByRole("button",{name:"Следующая страница выплат"})).toHaveCount(0);
 await queue.getByRole("button",{name:"Предыдущая страница выплат"}).click();
 await expect(queue.getByText("first-order",{exact:true})).toBeVisible();
 await expect(queue.getByRole("button",{name:"Предыдущая страница выплат"})).toHaveCount(0);
});

test("exact payout readback remains available after disappearing from the queue and fails closed on conflict",async({page})=>{
 await page.route("**/v1/admin/overview",route=>route.fulfill({json:{users:2}}));
 await page.route("**/v1/admin/records/**",route=>route.fulfill({json:{items:[],next_cursor:""}}));
 await page.route("**/v1/admin/operations**",route=>route.fulfill({json:{database:"RESPONDING",observed_at:"2026-12-01T10:00:00Z",workers:[],counts:{},payout_review_queue:{observed_candidates:0,items:[]}}}));
 const id="00000000-0000-0000-0000-00000000f001";
 const order="00000000-0000-0000-0000-00000000f002";
 let mode="pending";
 await page.route("**/v1/admin/finance/payouts/**",route=>{
  expect(route.request().method()).toBe("GET");
  if(mode==="missing")return route.fulfill({status:404,json:{}});
  if(mode==="denied")return route.fulfill({status:403,json:{}});
  const paid=mode==="paid"||mode==="contradictory"||mode==="missing-final";
  const conflict=mode==="conflict";
  const observation={payment_id:"789111",order_id:"external-order",deal_id:"456111",init_status:"CHECKED",init_reported_at:"2026-12-01T10:00:00Z",...((paid&&mode!=="missing-final")||conflict?{completed_reported_at:"2026-12-01T10:02:00Z"}:{}),...(conflict||mode==="contradictory"?{rejected_reported_at:"2026-12-01T10:04:00Z"}:{})};
  return route.fulfill({json:{instruction_id:mode==="wrong"?"00000000-0000-0000-0000-00000000f099":id,order_id:order,observed_at:new Date().toISOString(),status:{
   order_id:order,currency:"RUB",total_amount_minor:20000,platform_fee_minor:2000,beneficiary_amount_minor:18000,settlement_status:"PROVIDER_SETTLED",payout_status:paid?"PROVIDER_PAID_OUT":conflict?"BLOCKED":"INSTRUCTED",payout_reason_code:conflict?"PAYOUT_BANK_FINAL_STATUS_CONFLICT":paid?undefined:"PAYOUT_BANK_READBACK_PENDING",reconciliation_outcome:paid?"MATCHED":"NOT_RECONCILED",discrepancy_status:"NONE",disputed_amount_minor:0,execution_owner:"EXTERNAL_PROVIDER"
  },bank_observation:observation}});
 });
 await page.goto("/admin");
 await page.getByRole("button",{name:"Мониторинг",exact:true}).click();
 await expect(page.getByRole("region",{name:"Выплаты, требующие сверки"}).getByText("Нет записей для показа.",{exact:false})).toBeVisible();
 const lookup=page.getByRole("region",{name:"Точный статус выплаты"});
 await lookup.getByLabel("Идентификатор расчёта").fill(id);
 const check=lookup.getByRole("button",{name:"Проверить выплату"});
 await check.click();
 await expect(lookup.getByText("Банк принял запрос на выплату. Исполнение ещё не подтверждено.")).toBeVisible();
 await expect(lookup.getByText("789111",{exact:true})).toBeVisible();
 mode="paid";
 await check.click();
 await expect(lookup.getByText("Провайдер подтвердил выплату",{exact:true})).toBeVisible();
 await expect(lookup.getByText("Сверка с провайдером сошлась")).toBeVisible();
 mode="conflict";
 await check.click();
 await expect(lookup.getByText("Два противоречивых наблюдения; выплата не подтверждена")).toBeVisible();
 await expect(lookup.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 mode="contradictory";
 await check.click();
 await expect(lookup.getByRole("alert")).toBeVisible();
 await expect(lookup.getByText("789111",{exact:true})).toHaveCount(0);
 mode="missing-final";
 await check.click();
 await expect(lookup.getByText("Получены противоречивые сведения о выплате.")).toBeVisible();
 await expect(lookup.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 mode="wrong";
 await check.click();
 await expect(lookup.getByText("Сервер не подтвердил точный расчёт.")).toBeVisible();
 mode="missing";
 await check.click();
 await expect(lookup.getByText("Расчёт не найден. Это не подтверждает выплату.")).toBeVisible();
 mode="denied";
 await check.click();
 await expect(lookup.getByText("Нет полномочий.",{exact:true})).toBeVisible();
 await expect(lookup.getByText("789111",{exact:true})).toHaveCount(0);
});

test("operator sees blocked refund notification transport separately and loses record on revoked access",async({page})=>{
 let revoked=false,mismatch=false;
 const adminIdentity="123e4567-e89b-42d3-a456-426614174032";
 const foreignIdentity="123e4567-e89b-42d3-a456-426614174033";
 await page.route("**/v1/admin/overview",r=>r.fulfill({headers:{"X-APGIC-Admin-Identity":adminIdentity},json:{users:2}}));
 await page.route("**/v1/admin/operations**",r=>r.fulfill({json:{database:"RESPONDING",observed_at:"2026-12-01T10:00:00Z",workers:[],counts:{refund_notices_transport_blocked:1,notification_unconfirmed:0}}}));
 await page.route("**/v1/admin/records/**",r=>{
  const kind=new URL(r.request().url()).pathname.split("/").pop();
  if(kind!=="notifications")return r.fulfill({json:{items:[],next_cursor:""}});
  expect(r.request().headers()["x-apgic-admin-identity"]).toBe(adminIdentity);
  if(revoked)return r.fulfill({status:403,json:{}});
  return r.fulfill({headers:{"X-APGIC-Admin-Identity":mismatch?foreignIdentity:adminIdentity},json:{items:[{id:"123e4567-e89b-42d3-a456-426614174030",status:"TRANSPORT_NOT_CONFIGURED",action:"BOOKING_REFUND_CONFIRMED",resource_ref:"refund:123e4567-e89b-42d3-a456-426614174031",created_at:"2026-12-01T10:00:00Z"}],next_cursor:""}});
 });
 await page.goto("/admin");
 await page.getByRole("button",{name:"Мониторинг",exact:true}).click();
 await expect(page.getByText("Уведомления о возвратах без подключённой доставки",{exact:true}).locator("..").locator("dd")).toHaveText("1");
 await expect(page.getByText("Неподтверждённые уведомления",{exact:true}).locator("..").locator("dd")).toHaveText("0");
 const registry=page.getByRole("region",{name:"Реестры платформы"});
 await registry.getByLabel("Раздел").selectOption("notifications");
 await expect(registry.getByText("Уведомление зарегистрировано; доставка не подключена")).toBeVisible();
 await expect(registry.getByText(/BOOKING_REFUND_CONFIRMED/)).toBeVisible();
 await expect(registry.getByRole("button",{name:"Приоритетный повтор"})).toHaveCount(0);
 mismatch=true;
 await registry.getByRole("button",{name:"Обновить",exact:true}).click();
 await expect(registry.getByText("Сессия администратора изменена.")).toBeVisible();
 await expect(registry.getByText(/BOOKING_REFUND_CONFIRMED/)).toHaveCount(0);
 mismatch=false;
 await registry.getByRole("button",{name:"Обновить",exact:true}).click();
 await expect(registry.getByText("Уведомление зарегистрировано; доставка не подключена")).toBeVisible();
 revoked=true;
 await registry.getByRole("button",{name:"Обновить",exact:true}).click();
 await expect(registry.getByText("Нет полномочий администратора платформы.")).toBeVisible();
 await expect(registry.getByText(/BOOKING_REFUND_CONFIRMED/)).toHaveCount(0);
});
