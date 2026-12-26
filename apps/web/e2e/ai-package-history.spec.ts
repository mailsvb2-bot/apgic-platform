import {expect,test} from "@playwright/test";

// Browser acceptance uses synthetic signed owner results. The actual canonical
// PostgreSQL reservation and consumption owner is proved independently.
const id="00000000-0000-4000-8000-000000000001",foreign="00000000-0000-4000-8000-000000000099";
const personal={identity_id:id,as_of:"2026-12-25T13:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
const pkg={scope:"VERIFIED_AI_SESSION_PACKAGES",identity_id:id,checkout_state:"STORE_CHECKOUT_UNAVAILABLE",observed_at:"2026-12-25T13:00:00Z",
 items:[{entitlement_id:id,product_id:"00000000-0000-4000-8000-000000000002",order_id:"00000000-0000-4000-8000-000000000003",amount_minor:10000,currency:"RUB",store_method:"APPLE_IAP",verified_at:"2026-12-25T12:00:01Z",captured_at:"2026-12-25T12:00:00Z",valid_until:"2026-12-26T12:00:00Z",state:"ACTIVE",purchased_units:3,reserved_units:1,consumed_units:1,available_units:1}]};
const sub={identity_id:id,scope:"EXTERNAL_STORE_SUBSCRIPTIONS",observed_at:pkg.observed_at,items:[{entitlement_id:id,product_ref:"signed/subscription",access_state:"HOLD",access_allowed:false,purchase_recorded_at:pkg.observed_at,period_end_known:false,management:{entitlement_id:id,action:"MANAGE_EXTERNALLY",management_target:"https://apps.apple.com/account/subscriptions",billing_cancelled_by_apgic:false,reason_code:"EXTERNAL_STORE_MANAGEMENT_AVAILABLE"}}]};
for(const scenario of ["401","403","foreign","before-owner-changed","after-owner-changed","503","malformed","late-after-session-loss","auto-401","subscription-revoked","session-event"] as const){
 test(`AI package and subscription share signed cabinet: ${scenario}`,async({page})=>{
  if(scenario==="auto-401")await page.clock.install();
  let changed=false,ownerReads=0,reads=0,release!:()=>void,started!:()=>void;
  const gate=new Promise<void>(r=>release=r),inFlight=new Promise<void>(r=>started=r);
  await page.route("**/v1/client/personal",route=>{
   if(changed&&scenario==="before-owner-changed")return route.fulfill({json:{...personal,identity_id:foreign}});
   if(changed&&scenario==="after-owner-changed"&&++ownerReads>=2)return route.fulfill({json:{...personal,identity_id:foreign}});
   if(changed&&scenario==="session-event")return route.fulfill({status:401,json:{}});
   return route.fulfill({json:personal});
  });
  await page.route("**/v1/client/waitlist",route=>route.fulfill({json:{identity_id:id,entries:[]}}));
  await page.route("**/v1/academy/bank/orders",route=>route.fulfill({json:{identity_id:id,orders:[]}}));
  await page.route("**/v1/finance/subscriptions?*",route=>route.fulfill(changed&&scenario==="subscription-revoked"?{status:401,json:{}}:{json:sub}));
  await page.route("**/v1/finance/ai-packages?*",async route=>{
   expect(route.request().method()).toBe("GET");reads++;
   if(!changed)return route.fulfill({json:pkg});
   if(scenario==="late-after-session-loss"){started();await gate;return route.fulfill({json:pkg});}
   if(scenario==="foreign")return route.fulfill({json:{...pkg,identity_id:foreign}});
   if(scenario==="malformed")return route.fulfill({json:{...pkg,items:[{...pkg.items[0],available_units:999}]}});
   if(["401","403","503","auto-401"].includes(scenario))return route.fulfill({status:scenario==="auto-401"?401:Number(scenario),json:{}});
   return route.fulfill({json:pkg});
  });
  await page.goto("/personal");
  const panel=page.getByRole("region",{name:"Пакеты ИИ-сессий"});
  const subscription=page.getByRole("region",{name:"Подписки в магазинах приложений"});
  await subscription.getByRole("button",{name:"Проверить подписки"}).click();
  await expect(subscription.getByText("signed/subscription")).toBeVisible();
  await panel.getByRole("button",{name:"Проверить пакеты"}).click();
  await expect(panel.getByText("Приобретено сессий")).toBeVisible();
  await expect(panel.getByText("Ожидает запуска")).toBeVisible();
  await expect(panel.getByText("Доступно",{exact:true})).toBeVisible();
  await expect(panel.getByRole("heading",{name:"Пакет 00000000-0000-4000-8000-000000000002"})).toBeVisible();
  await expect(panel.getByText("Исходный заказ:",{exact:false})).toContainText("100,00 RUB");
  changed=true;const before=reads;
  if(scenario==="auto-401")await page.clock.fastForward(6000);
  else if(scenario==="session-event")await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
  else if(scenario==="subscription-revoked")await subscription.getByRole("button",{name:"Проверить подписки"}).click();
  else await panel.getByRole("button",{name:"Проверить пакеты"}).click();
  if(scenario==="late-after-session-loss"){
   await inFlight;
   await page.route("**/v1/client/personal",route=>route.fulfill({status:401,json:{}}));
   await page.getByRole("button",{name:"Обновить историю"}).click();
   release();
  }
  await expect(panel.getByText("Исходный заказ:",{exact:false})).toHaveCount(0);
  await expect(panel.getByText("Приобретено сессий")).toHaveCount(0);
  if(scenario==="503"||scenario==="malformed"){
   await expect(panel.getByRole("alert")).toBeVisible();
   await expect(subscription.getByText("signed/subscription")).toBeVisible();
   await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
  }else{
   await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
   await expect(panel).toHaveCount(0);await expect(subscription).toHaveCount(0);
   if(scenario==="before-owner-changed")expect(reads).toBe(before);
  }
 });
}

test("unsigned personal cabinet cannot open private package history",async({page})=>{
 let reads=0;
 await page.route("**/v1/client/personal",r=>r.fulfill({status:401,json:{}}));
 await page.route("**/v1/finance/ai-packages?*",r=>{reads++;return r.fulfill({json:pkg});});
 await page.goto("/personal");
 await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
 await expect(page.getByRole("region",{name:"Пакеты ИИ-сессий"})).toHaveCount(0);
 expect(reads).toBe(0);
});
