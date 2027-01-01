import {specialistWorkspaceFixture} from "./specialist-workspace-fixture";
import {expect,test} from "@playwright/test";

const booking="11111111-1111-4111-8111-111111111111";
const order="22222222-2222-4222-8222-222222222222";

test("Practice OS reaches commercial and distribution owners on mobile",async({page})=>{
 await page.setViewportSize({width:390,height:844});
 const date=new Date();date.setDate(15);date.setHours(12,0,0,0);
 const end=new Date(date.getTime()+3600000);
 await page.route("**/v1/specialist/schedule-policy",r=>r.fulfill({json:{identity_id:"123e4567-e89b-42d3-a456-426614174000",policy:null}}));
 await page.route("**/v1/specialist/workspace?*",r=>r.fulfill({json:specialistWorkspaceFixture(r,[{
  slot_id:"slot",booking_id:booking,order_id:order,booking_state:"COMPLETED",consultation_state:"COMPLETED",starts_at:date.toISOString(),ends_at:end.toISOString()
 }])}));
 let phase: "INSTRUCTED" | "BLOCKED" | "PROVIDER_PAID_OUT" | "NOT_ELIGIBLE" = "INSTRUCTED";
 let settled = true;
 let outcome = "NOT_RECONCILED";
 let holdReasons: string[] | undefined;
 let blockReason = "PAYOUT_REFUND_BLOCKED";
 let pendingBank = false;
 let currency = "RUB";
 let total = 500000;
 let commissionPolicy: unknown = "v1";
 let beneficiaryAmount: number | undefined = 425000;
 await page.route("**/v1/finance/orders/"+order+"/status",r=>r.fulfill({json:{
  order_id:order,execution_owner:"EXTERNAL_PROVIDER",currency,total_amount_minor:total,
  platform_fee_minor:holdReasons ? undefined : 75000,beneficiary_amount_minor:holdReasons ? undefined : beneficiaryAmount,commission_policy_version:commissionPolicy,
  settlement_status:holdReasons ? "HELD" : settled ? "PROVIDER_SETTLED" : "INSTRUCTED",settlement_hold_reasons:holdReasons,payout_status:phase,payout_reason_code:phase === "BLOCKED" ? blockReason : pendingBank ? "PAYOUT_BANK_READBACK_PENDING" : undefined,reconciliation_outcome:outcome,discrepancy_status:"NONE",disputed_amount_minor:0
 }}));
 await page.goto("/specialist");
 const nav=page.getByRole("navigation",{name:"Навигация кабинета специалиста"});
 await nav.getByRole("button",{name:"Расписание"}).click();
 await expect(page.getByRole("link",{name:"История встречи"})).toHaveAttribute("href","/specialist/consultations/"+booking);
 await page.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(page.getByText("Инструкция выплаты сформирована. Провайдер ещё не подтвердил выплату.")).toBeVisible();
 await expect(page.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 await expect(page.getByText("Рассчитанная доля специалиста",{exact:true})).toBeVisible();
 pendingBank = true;
 await page.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(page.getByText("Банк принял запрос на выплату. Исполнение ещё не подтверждено.")).toBeVisible();
 await expect(page.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 pendingBank = false;
 phase = "NOT_ELIGIBLE";
 holdReasons = ["REFUND_PENDING","REFUNDED_BEFORE_SETTLEMENT"];
 await page.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(page.getByText("Провайдер подтвердил возврат до расчёта. Инструкция расчёта не сформирована.",{exact:true})).toBeVisible();
 await expect(page.getByText("Рассчитанная доля специалиста",{exact:true})).toHaveCount(0);
 holdReasons = undefined;
 phase = "BLOCKED";
 await page.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(page.getByText("Выплата приостановлена: по заказу есть возврат.",{exact:true})).toBeVisible();
 await expect(page.getByText("Провайдер сообщил об отказе в выплате",{exact:true})).toHaveCount(0);
 blockReason = "PAYOUT_PROVIDER_ELIGIBILITY_REVOKED";
 await page.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(page.getByText("Провайдер отозвал подтверждение условий выплаты. Сведений об исполнении пока нет.",{exact:true})).toBeVisible();
 await expect(page.getByText("Провайдер сообщил об отказе в выплате",{exact:true})).toHaveCount(0);
 await expect(page.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 blockReason = "PAYOUT_RECEIPT_REFERENCE_CONFLICT";
 await page.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(page.getByText("Подтверждение выплаты относится к нескольким расчётам. Финансовая служба должна проверить сведения.")).toBeVisible();
 await expect(page.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 await expect(page.getByText("Рассчитанная доля специалиста",{exact:true})).toBeVisible();
 blockReason = "PAYOUT_INCOMING_REFERENCE_REUSED";
 await page.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(page.getByText("Получено подтверждение входящего платежа вместо выплаты. Финансовая служба должна проверить сведения.",{exact:true})).toBeVisible();
 await expect(page.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 await expect(page.getByText("Рассчитанная доля специалиста",{exact:true})).toBeVisible();
 blockReason = "PAYOUT_PROVIDER_REJECTED";
 await page.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(page.getByText("Провайдер сообщил об отказе в выплате")).toBeVisible();
 const statusView = page.getByRole("region",{name:"Финансовый статус заказа"});
 settled = true;
 outcome = "MATCHED";
 await statusView.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(statusView.getByRole("alert")).toHaveText("Не удалось подтвердить статус на сервере. Повторите проверку.");
 await expect(statusView.getByText("Сверка с провайдером сошлась",{exact:true})).toHaveCount(0);
 settled = false;
 outcome = "NOT_RECONCILED";
 phase = "PROVIDER_PAID_OUT";
 await page.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(page.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 await expect(page.getByRole("region",{name:"Финансовый статус заказа"}).getByRole("alert")).toHaveText("Не удалось подтвердить статус на сервере. Повторите проверку.");
 settled = true;
 outcome = "MATCHED";
 await page.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(page.getByText("Провайдер подтвердил выплату")).toBeVisible();
 await expect(page.getByText("Провайдер выплатил специалисту",{exact:true})).toBeVisible();
 await expect(page.getByText("Рассчитанная доля специалиста",{exact:true})).toHaveCount(0);
 await expect(statusView.getByText("Сверка с провайдером сошлась",{exact:true})).toBeVisible();
 phase = "BLOCKED";
 blockReason = "PAYOUT_BANK_FINAL_STATUS_CONFLICT";
 outcome = "NOT_RECONCILED";
 await statusView.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(statusView.getByText("Банк сообщил противоречивые окончательные статусы выплаты. Финансовая служба должна проверить сведения.",{exact:true})).toBeVisible();
 await expect(statusView.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 await expect(statusView.getByText("Сверка с провайдером сошлась",{exact:true})).toHaveCount(0);
 await expect(statusView.getByText("Рассчитанная доля специалиста",{exact:true})).toBeVisible();
 phase = "PROVIDER_PAID_OUT";
 outcome = "MATCHED";
 for (const [invalidCurrency, invalidTotal, invalidPolicy] of [["invalid",500000,"v1"], ["RUB",500001,"v1"], ["RUB",500000,{code:"v1"}]] as const) {
  currency = invalidCurrency;
  total = invalidTotal;
  commissionPolicy = invalidPolicy;
  await statusView.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
  await expect(statusView.getByRole("alert")).toHaveText("Не удалось подтвердить статус на сервере. Повторите проверку.");
  await expect(statusView.getByText("Провайдер подтвердил выплату")).toHaveCount(0);
 }
 currency = "RUB";
 total = 500000;
 commissionPolicy = "v1";
 beneficiaryAmount = undefined;
 await statusView.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(statusView.getByRole("alert")).toHaveText("Не удалось подтвердить статус на сервере. Повторите проверку.");
 await expect(statusView.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 beneficiaryAmount = 425000;
 await statusView.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(statusView.getByText("Провайдер подтвердил выплату")).toBeVisible();
 await nav.getByRole("button",{name:"Группы и вебинары"}).click();
 await expect(page.getByRole("link",{name:"Управлять мероприятиями"})).toHaveAttribute("href","/organization/live-events");
 await nav.getByRole("button",{name:"Привлечение клиентов"}).click();
 await expect(page.getByRole("heading",{name:"Привлечение клиентов",exact:true})).toBeVisible();
 await nav.getByRole("button",{name:"Принимать сейчас"}).click();
 await expect(page.getByRole("heading",{name:"Моя доступность"})).toBeVisible();
});

test("finance owner sees the provider chain and operational exception as separate readback facts", async ({page}) => {
 let matched = false;
 await page.route("**/v1/finance/orders/"+order+"/status", route=>route.fulfill({json:{
   order_id:order,currency:"RUB",total_amount_minor:20000,platform_fee_minor:2000,beneficiary_amount_minor:18000,
   settlement_status:"PROVIDER_SETTLED",payout_status:"PROVIDER_PAID_OUT",
   reconciliation_outcome:matched?"MATCHED":"MISMATCH",discrepancy_status:"RESOLVED",
   discrepancy_resolution_kind:matched?"SUPERSEDED_BY_MATCHED_RECONCILIATION":"OPERATIONAL_EXCEPTION_ACCEPTED",
   disputed_amount_minor:0,execution_owner:"EXTERNAL_PROVIDER",
   revenue_assurance:matched?"PASS":"PASS_WITH_EXCEPTION",
   revenue_reason_code:matched?"REVENUE_RECONCILED":"REVENUE_TYPED_EXCEPTION"
 }}));
 await page.goto("/orders/"+order+"/finance");
 const view=page.getByRole("region",{name:"Финансовый статус заказа"});
 const refresh=view.getByRole("button",{name:"Проверить расчёт и выплату"});
 await refresh.click();
 await expect(view.getByText("Цепочка подтверждений собрана с зарегистрированным расхождением; это не успешная сверка.",{exact:true})).toBeVisible();
 await expect(view.getByText("Расхождение закрыто как операционное исключение, не как успешная сверка.",{exact:true})).toBeVisible();
 matched=true;
 await refresh.click();
 await expect(view.getByText("Цепочка финансовых подтверждений и сверка подтверждены.",{exact:true})).toBeVisible();
 await expect(view.getByText("Расхождение закрыто по результату повторной сверки.",{exact:true})).toBeVisible();
});

 test("operational overview distinguishes unavailable data from an empty practice",async({page})=>{
 let unavailable=true;
 await page.route("**/v1/specialist/schedule-policy",r=>r.fulfill({json:{identity_id:"123e4567-e89b-42d3-a456-426614174000",policy:null}}));
 await page.route("**/v1/specialist/workspace?*",r=>unavailable?r.fulfill({status:503,json:{}}):r.fulfill({json:specialistWorkspaceFixture(r,[])}));
 await page.goto("/specialist");
 await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Обзор практики"}).click();
 await expect(page.getByText("Не удалось загрузить календарь и записи.")).toBeVisible();
 await expect(page.getByRole("region",{name:"Показатели практики за выбранный месяц"})).toHaveCount(0);
 unavailable=false;
 await page.getByRole("button",{name:"Обновить",exact:true}).click();
 await expect(page.getByRole("region",{name:"Показатели практики за выбранный месяц"})).toBeVisible();
 await page.getByRole("button",{name:"Управлять расписанием"}).click();
 await expect(page.getByRole("button",{name:"Добавить свободное время"})).toBeVisible();
});

test("finance screen rejects unproven instructions and cannot show a bank rejection for an unsettled order", async ({page}) => {
 let settlement = "INSTRUCTED";
 let payout = "INSTRUCTED";
 let reason: string | undefined;
 await page.route("**/v1/finance/orders/"+order+"/status", route => route.fulfill({json: {
  order_id:order,execution_owner:"EXTERNAL_PROVIDER",currency:"RUB",total_amount_minor:500000,
  platform_fee_minor:75000,beneficiary_amount_minor:425000,settlement_status:settlement,
  payout_status:payout,payout_reason_code:reason,reconciliation_outcome:"NOT_RECONCILED",
  discrepancy_status:"NONE",disputed_amount_minor:0
 }}));
 await page.goto("/orders/"+order+"/finance");
 const view = page.getByRole("region", {name:"Финансовый статус заказа"});
 const refresh = view.getByRole("button", {name:"Проверить расчёт и выплату"});
 await refresh.click();
 await expect(view.getByRole("alert")).toHaveText("Не удалось подтвердить статус на сервере. Повторите проверку.");
 await expect(view.getByText(/Инструкция выплаты сформирована/)).toHaveCount(0);

 payout = "AWAITING_PROVIDER_ELIGIBILITY";
 await refresh.click();
 await expect(view.getByText(/Провайдер ещё не подтвердил расчёт/)).toBeVisible();

 payout = "BLOCKED";
 reason = "PAYOUT_PROVIDER_REJECTED";
 await refresh.click();
 await expect(view.getByRole("alert")).toBeVisible();
 await expect(view.getByText(/Провайдер сообщил об отказе/)).toHaveCount(0);

 settlement = "PROVIDER_SETTLED";
 await refresh.click();
 await expect(view.getByText(/Провайдер сообщил об отказе/)).toBeVisible();
 await expect(view.getByText("Провайдер подтвердил выплату", {exact:true})).toHaveCount(0);
});

test("finance screen exits a stalled check and can confirm on retry",async({page})=>{
 const endpoint="**/v1/finance/orders/"+order+"/status";
 let attempts=0;
 await page.route(endpoint,async route=>{
  if(++attempts===1)return; // No response headers arrive during the first read.
  await route.fulfill({json:{
   order_id:order,execution_owner:"EXTERNAL_PROVIDER",currency:"RUB",total_amount_minor:500000,
   settlement_status:"PROVIDER_SETTLED",payout_status:"PROVIDER_PAID_OUT",
   platform_fee_minor:75000,beneficiary_amount_minor:425000,
   reconciliation_outcome:"MATCHED",discrepancy_status:"NONE",disputed_amount_minor:0
  }});
 });
 await page.goto("/orders/"+order+"/finance");
 await page.clock.install();
 const view=page.getByRole("region",{name:"Финансовый статус заказа"});
 const refresh=view.getByRole("button",{name:"Проверить расчёт и выплату"});
 await Promise.all([page.waitForRequest(endpoint),refresh.click()]);
 await expect(view.getByRole("button",{name:"Проверяем статус…"})).toBeDisabled();
 await page.clock.runFor(8000);
 await expect(view.getByRole("alert")).toHaveText("Сервер не ответил вовремя. Повторите проверку.");
 await expect(view.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 await refresh.click();
 await expect(view.getByText("Провайдер подтвердил выплату",{exact:true})).toBeVisible();
 expect(attempts).toBe(2);
});

test("calendar rejects damaged provider rows and recovers without hiding valid payouts permanently",async({page})=>{
 const start=new Date();start.setDate(15);start.setHours(12,0,0,0);
 const end=new Date(start.getTime()+3600000);
 const valid={slot_id:"slot",booking_id:booking,order_id:order,booking_state:"COMPLETED",consultation_state:"COMPLETED",starts_at:start.toISOString(),ends_at:end.toISOString()};
 let entry:unknown={...valid,starts_at:"not a timestamp"};
 await page.route("**/v1/specialist/schedule-policy",r=>r.fulfill({json:{identity_id:"123e4567-e89b-42d3-a456-426614174000",policy:null}}));
 await page.route("**/v1/specialist/workspace?*",r=>r.fulfill({json:specialistWorkspaceFixture(r,[entry])}));
 await page.route("**/v1/finance/orders/"+order+"/status",r=>r.fulfill({json:{
  order_id:order,execution_owner:"EXTERNAL_PROVIDER",currency:"RUB",total_amount_minor:500000,
  settlement_status:"PROVIDER_SETTLED",payout_status:"PROVIDER_PAID_OUT",
  platform_fee_minor:75000,beneficiary_amount_minor:425000,
  reconciliation_outcome:"MATCHED",discrepancy_status:"NONE",disputed_amount_minor:0
 }}));
 const errors:string[]=[];page.on("pageerror",error=>errors.push(error.message));
 await page.goto("/specialist");
 await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Расписание"}).click();
 const view=page.getByRole("region",{name:"Календарь и записи специалиста"});
 await expect(view.getByRole("alert")).toHaveText("Сервер не подтвердил список записей.");
 await expect(view.getByRole("button",{name:"Проверить расчёт и выплату"})).toHaveCount(0);
 entry=valid;
 await view.getByRole("button",{name:"Обновить",exact:true}).click();
 await view.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(view.getByText("Провайдер подтвердил выплату",{exact:true})).toBeVisible();
 expect(errors).toEqual([]);
});

test("specialist reads the exact bank payout in currencies with different minor units",async({page})=>{
 let currency="JPY",fee=21,beneficiary=300;
 await page.route("**/v1/finance/orders/"+order+"/status",route=>route.fulfill({json:{
  order_id:order,execution_owner:"EXTERNAL_PROVIDER",currency,total_amount_minor:fee+beneficiary,
  platform_fee_minor:fee,beneficiary_amount_minor:beneficiary,commission_policy_version:"v1",
  settlement_status:"PROVIDER_SETTLED",payout_status:"PROVIDER_PAID_OUT",reconciliation_outcome:"MATCHED",
  discrepancy_status:"NONE",disputed_amount_minor:0
 }}));
 await page.goto("/orders/"+order+"/finance");
 const view=page.getByRole("region",{name:"Финансовый статус заказа"});
 const refresh=view.getByRole("button",{name:"Проверить расчёт и выплату"});
 await refresh.click();
 await expect(view.getByText(/^321\s*¥$/)).toBeVisible();
 await expect(view.getByText(/^300\s*¥$/)).toBeVisible();
 currency="KWD";fee=123;beneficiary=4567;
 await refresh.click();
 await expect(view.getByText(/^4,690\s*KWD$/)).toBeVisible();
 await expect(view.getByText(/^4,567\s*KWD$/)).toBeVisible();
});

test("finance screen never shows a partial or premature specialist amount",async({page})=>{
 let phase:"partial"|"held-with-money"|"held"|"corrected"="partial";
 await page.route("**/v1/finance/orders/"+order+"/status",route=>route.fulfill({json:{
  order_id:order,execution_owner:"EXTERNAL_PROVIDER",currency:"RUB",total_amount_minor:500000,
  settlement_status:phase==="held"||phase==="held-with-money"?"HELD":"INSTRUCTED",
  payout_status:phase==="held"||phase==="held-with-money"?"NOT_ELIGIBLE":"AWAITING_PROVIDER_ELIGIBILITY",
  platform_fee_minor:phase==="partial"||phase==="held"?undefined:75000,
  beneficiary_amount_minor:phase==="held"?undefined:425000,
  settlement_hold_reasons:phase==="held"?["REFUNDED_BEFORE_SETTLEMENT"]:undefined,
  reconciliation_outcome:"NOT_RECONCILED",discrepancy_status:"NONE",disputed_amount_minor:0,
 }}));
 await page.goto("/orders/"+order+"/finance");
 const view=page.getByRole("region",{name:"Финансовый статус заказа"});
 const refresh=view.getByRole("button",{name:"Проверить расчёт и выплату"});
 for(const broken of ["partial","held-with-money"] as const){
  phase=broken;
  await refresh.click();
  await expect(view.getByRole("alert")).toBeVisible();
  await expect(view.getByText("Рассчитанная доля специалиста",{exact:true})).toHaveCount(0);
 }
 phase="held";
 await refresh.click();
 await expect(view.getByText(/Провайдер подтвердил возврат до расчёта/)).toBeVisible();
 await expect(view.getByText("Рассчитанная доля специалиста",{exact:true})).toHaveCount(0);
 phase="corrected";
 await refresh.click();
 await expect(view.getByText("Рассчитанная доля специалиста",{exact:true})).toBeVisible();
 await expect(view.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
});

test("returning to the finance screen rechecks a paid status and removes obsolete bank proof",async({page})=>{
 let phase:"paid"|"conflict"|"denied"="paid";
 let calls=0;
 await page.route("**/v1/finance/orders/"+order+"/status",route=>{
  calls++;
  if(phase==="denied")return route.fulfill({status:403,json:{}});
  return route.fulfill({json:{
   order_id:order,execution_owner:"EXTERNAL_PROVIDER",currency:"RUB",total_amount_minor:500000,
   platform_fee_minor:75000,beneficiary_amount_minor:425000,commission_policy_version:"v1",
   settlement_status:"PROVIDER_SETTLED",
   payout_status:phase==="paid"?"PROVIDER_PAID_OUT":"BLOCKED",
   payout_reason_code:phase==="conflict"?"PAYOUT_BANK_FINAL_STATUS_CONFLICT":undefined,
   reconciliation_outcome:phase==="paid"?"MATCHED":"NOT_RECONCILED",
   discrepancy_status:"NONE",disputed_amount_minor:0
  }});
 });
 await page.clock.install();
 await page.goto("/orders/"+order+"/finance");
 const view=page.getByRole("region",{name:"Финансовый статус заказа"});
 await view.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
 await expect(view.getByText("Провайдер подтвердил выплату",{exact:true})).toBeVisible();
 await expect(view.locator("time")).toBeVisible();
 const visibility=async(state:"hidden"|"visible")=>page.evaluate(value=>{
  Object.defineProperty(document,"visibilityState",{configurable:true,value});
  document.dispatchEvent(new Event("visibilitychange"));
 },state);
 await visibility("hidden");
 await expect(view.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 await expect(view.locator("time")).toHaveCount(0);
 await page.clock.fastForward(60_000);
 expect(calls).toBe(1);
 phase="conflict";
 await visibility("visible");
 await expect(view.getByText(/противоречивые окончательные статусы выплаты/)).toBeVisible();
 await expect(view.getByText("Провайдер подтвердил выплату",{exact:true})).toHaveCount(0);
 expect(calls).toBe(2);
 phase="denied";
 await page.clock.fastForward(60_000);
 await expect(view.getByRole("alert")).toBeVisible();
 await expect(view.getByText(/противоречивые окончательные статусы выплаты/)).toHaveCount(0);
 expect(calls).toBe(3);
 await page.clock.fastForward(60_000);
 expect(calls).toBe(3);
});

test("specialist calendar discards prior account slot-offer response on session transition",async({page})=>{
 const first="123e4567-e89b-42d3-a456-426614174000",second="123e4567-e89b-42d3-a456-426614174003";
 let owner=first,started=false,release:()=>void=()=>{};
 const delayed=new Promise<void>(resolve=>{release=resolve;});
 await page.route("**/v1/specialist/schedule-policy",r=>r.fulfill({json:{identity_id:owner,policy:null}}));
 await page.route("**/v1/specialist/workspace?*",r=>r.fulfill({json:specialistWorkspaceFixture(r,[],owner)}));
 await page.route("**/v1/specialist/offers",async r=>{started=true;await delayed;await r.fulfill({json:{offers:[{id:"old-owner-offer",topic_id:"anxiety",state:"ACTIVE"}]}});});
 await page.goto("/specialist");
 await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Расписание"}).click();
 const panel=page.getByRole("region",{name:"Календарь и записи специалиста"});
 await panel.getByRole("button",{name:"Добавить свободное время"}).click();
 await expect.poll(()=>started).toBe(true);
 owner=second;
 await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
 await expect(panel.getByRole("heading",{name:"Предстоящие записи (0)"})).toBeVisible();
 const oldResponse=page.waitForResponse(r=>r.url().endsWith("/v1/specialist/offers"));
 release();await (await oldResponse).finished();
 await page.evaluate(async()=>{await new Promise<void>(r=>requestAnimationFrame(()=>r()));await new Promise<void>(r=>requestAnimationFrame(()=>r()));});
 await expect(panel.getByRole("heading",{name:"Новое свободное время"})).toHaveCount(0);
 await expect(panel.locator('option[value="old-owner-offer"]')).toHaveCount(0);
});
