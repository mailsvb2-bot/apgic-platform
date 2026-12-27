import {expect,test} from "@playwright/test";

// Browser-only UI acceptance with separately synthetic signed owner results.
const id="00000000-0000-4000-8000-000000000001",owner="00000000-0000-4000-8000-000000000002",foreign="00000000-0000-4000-8000-000000000099";
const personal={identity_id:owner,as_of:"2026-12-25T13:00:00Z",preferences:{display_name:"Тестовый клиент",locale:"ru",time_zone:"Europe/Moscow"},upcoming:[],history:[],requests:[]};
const history={identity_id:owner,scope:"EXTERNAL_STORE_SUBSCRIPTIONS",observed_at:"2026-12-25T13:00:00Z",items:[{entitlement_id:id,product_ref:"catalog/subscription",access_state:"HOLD",access_allowed:false,purchase_recorded_at:"2026-12-25T12:00:00Z",provider_observed_at:"2026-12-25T12:30:00Z",period_end_known:false,lifecycle_notice:{purpose:"STORE_SUBSCRIPTION_HOLD",state:"TRANSPORT_NOT_CONFIGURED",created_at:"2026-12-25T12:31:00Z"},management:{entitlement_id:id,action:"MANAGE_EXTERNALLY",management_target:"https://apps.apple.com/account/subscriptions",billing_cancelled_by_apgic:false,reason_code:"EXTERNAL_STORE_MANAGEMENT_AVAILABLE"}}]};
for(const scenario of ["401","403","foreign","503","malformed","forged-delivery","late-after-session-loss","automatic-401"] as const){
 test(`personal subscription preserves signed cabinet boundary: ${scenario}`,async({page})=>{
  if(scenario==="automatic-401")await page.clock.install();
  let changed=false,reads=0,release!:()=>void,started!:()=>void;
  const gate=new Promise<void>(resolve=>release=resolve),inFlight=new Promise<void>(resolve=>started=resolve);
  await page.route("**/v1/client/personal",route=>route.fulfill({json:personal}));
  await page.route("**/v1/client/waitlist",route=>route.fulfill({json:{identity_id:owner,entries:[]}}));
  await page.route("**/v1/academy/bank/orders",route=>route.fulfill({json:{identity_id:owner,orders:[]}}));
  await page.route("**/v1/finance/subscriptions?*",async route=>{
   expect(route.request().method()).toBe("GET");reads++;
   if(!changed)return route.fulfill({json:history});
   if(scenario==="late-after-session-loss"){started();await gate;return route.fulfill({json:history});}
   if(scenario==="foreign")return route.fulfill({json:{...history,identity_id:foreign,items:[{...history.items[0],product_ref:"foreign/subscription"}]}});
   if(scenario==="malformed")return route.fulfill({json:{...history,items:[{...history.items[0],access_allowed:true}]}});
   if(scenario==="forged-delivery")return route.fulfill({json:{...history,items:[{...history.items[0],lifecycle_notice:{...history.items[0].lifecycle_notice,state:"DELIVERED"}}]}});
   return route.fulfill({status:scenario==="automatic-401"?401:Number(scenario),json:{}});
  });
  await page.goto("/personal");
  const panel=page.getByRole("region",{name:"Подписки в магазинах приложений"});
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
  expect(reads).toBe(0);
  await panel.getByRole("button",{name:"Проверить подписки"}).click();
  await expect(panel.getByText("Доступ приостановлен по событию магазина. Право по подписке: не действует.")).toBeVisible();
  await expect(panel.getByText("Срок окончания: неизвестен.")).toBeVisible();
  await expect(panel.getByText("Изменение подписки зафиксировано в APGIC. Внешнее уведомление не отправлено: доставка ещё не настроена.")).toBeVisible();
  await expect(panel.getByRole("button",{name:"Управлять подпиской в магазине"})).not.toHaveAttribute("href");
  changed=true;
  const before=reads;
  if(scenario==="automatic-401")await page.clock.fastForward(6000);
  else await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
  await expect.poll(()=>reads).toBeGreaterThan(before);
  if(scenario==="late-after-session-loss"){
   await inFlight;
   await page.route("**/v1/client/personal",route=>route.fulfill({status:401,json:{}}));
   await page.getByRole("button",{name:"Обновить историю"}).click();
   release();
  }
  await expect(panel.getByText("catalog/subscription")).toHaveCount(0);
  await expect(panel.getByRole("button",{name:"Управлять подпиской в магазине"})).toHaveCount(0);
  await expect(page.getByText("foreign/subscription")).toHaveCount(0);
  if(scenario==="503"||scenario==="malformed"||scenario==="forged-delivery"){
   await expect(panel.getByRole("alert")).toBeVisible();
   await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
  }else{
   await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
   await expect(panel).toHaveCount(0);
  }
 });
}

test("unsigned personal cabinet cannot open subscription history",async({page})=>{
 let reads=0;
 await page.route("**/v1/client/personal",r=>r.fulfill({status:401,json:{}}));
 await page.route("**/v1/finance/subscriptions?*",r=>{reads++;return r.fulfill({json:history});});
 await page.goto("/personal");
 await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
 await expect(page.getByRole("region",{name:"Подписки в магазинах приложений"})).toHaveCount(0);
 expect(reads).toBe(0);
});

for(const scenario of ["owner-changed","owner-changed-after-history","subscription-removed"] as const){
 test(`subscription management revalidates current owner and exact store: ${scenario}`,async({page})=>{
  let stale=false,changedAfterHistory=false,external=0;
  await page.route("https://apps.apple.com/**",r=>{external++;return r.abort();});
  await page.route("**/v1/client/personal",r=>r.fulfill({json:stale&&(scenario==="owner-changed"||changedAfterHistory)?{...personal,identity_id:foreign}:personal}));
  await page.route("**/v1/client/waitlist",r=>r.fulfill({json:{identity_id:owner,entries:[]}}));
  await page.route("**/v1/academy/bank/orders",r=>r.fulfill({json:{identity_id:owner,orders:[]}}));
  await page.route("**/v1/finance/subscriptions?*",r=>{if(stale&&scenario==="owner-changed-after-history")changedAfterHistory=true;return r.fulfill({json:stale&&scenario==="subscription-removed"?{...history,items:[]}:history});});
  await page.goto("/personal");
  const panel=page.getByRole("region",{name:"Подписки в магазинах приложений"});
  await panel.getByRole("button",{name:"Проверить подписки"}).click();
  const management=panel.getByRole("button",{name:"Управлять подпиской в магазине"});
  await expect(management).toBeVisible();
  stale=true;
  await management.click();
  await expect(management).toHaveCount(0);
  if(scenario!=="subscription-removed")await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
  else await expect(panel.getByRole("alert")).toBeVisible();
  expect(external).toBe(0);
  await expect(page).toHaveURL(/\/personal$/);
 });
}


for(const activation of ["click","keyboard"] as const){
 test(`subscription management navigates only after fresh owner and exact target: ${activation}`,async({page})=>{
  let personalReads=0,historyReads=0;
  const external:string[]=[];
  // No request can leave the isolated browser; the official store URL is
  // observed at the browser boundary and deliberately aborted.
  await page.route("**/*",r=>{
   const url=new URL(r.request().url());
   if(url.hostname==="127.0.0.1")return r.continue();
   external.push(url.href);
   return r.abort();
  });
  await page.route("**/v1/client/personal",r=>{personalReads++;return r.fulfill({json:personal});});
  await page.route("**/v1/client/waitlist",r=>r.fulfill({json:{identity_id:owner,entries:[]}}));
  await page.route("**/v1/academy/bank/orders",r=>r.fulfill({json:{identity_id:owner,orders:[]}}));
  await page.route("**/v1/finance/subscriptions?*",r=>{historyReads++;return r.fulfill({json:history});});
  await page.goto("/personal");
  const panel=page.getByRole("region",{name:"Подписки в магазинах приложений"});
  await panel.getByRole("button",{name:"Проверить подписки"}).click();
  const management=panel.getByRole("button",{name:"Управлять подпиской в магазине"});
  await expect(management).toBeVisible();
  expect(await panel.locator("a[href*='apps.apple.com']").count()).toBe(0);
  expect(external).toEqual([]);
  const beforePersonal=personalReads,beforeHistory=historyReads;
  if(activation==="keyboard")await management.press("Enter");
  else await management.click();
  await expect.poll(()=>external).toEqual(["https://apps.apple.com/account/subscriptions"]);
  expect(historyReads).toBeGreaterThan(beforeHistory);
  expect(personalReads).toBeGreaterThanOrEqual(beforePersonal+2);
 });
}
