import {expect,test} from "@playwright/test";
const owner="00000000-0000-4000-8000-000000000001",event="00000000-0000-4000-8000-000000000002",foreign="00000000-0000-4000-8000-000000000099";
const timestamp="2026-12-26T13:00:00Z";
const personal={identity_id:owner,as_of:timestamp,preferences:{display_name:"Тестовый клиент",locale:"ru",time_zone:"Europe/Moscow"},upcoming:[],history:[],requests:[]};
const item={id:owner,event_id:event,product_id:event,title:"Оплаченный вебинар",price_minor:52000,currency:"RUB",state:"CONSUMED",expires_at:timestamp,payment_available:false,payment_status:"CAPTURED",refund_status:"NONE",registration_state:"REGISTERED",payment_verified:true,event_state:"PUBLISHED",starts_at:timestamp};
const history={identity_id:owner,observed_at:timestamp,items:[item]};
for(const scenario of ["refund","401","foreign","503","malformed"] as const){
 test(`paid event recovery retains only verified same-owner history: ${scenario}`,async({page})=>{
  let changed=false,reads=0;
  await page.route("**/v1/client/personal",route=>route.fulfill({json:personal}));
  await page.route("**/v1/client/waitlist",route=>route.fulfill({json:{identity_id:owner,entries:[]}}));
  await page.route("**/v1/academy/bank/orders",route=>route.fulfill({json:{identity_id:owner,orders:[]}}));
  await page.route("**/v1/live-events/me/purchases?*",route=>{
   expect(route.request().method()).toBe("GET");reads++;
   if(!changed)return route.fulfill({json:history});
   if(scenario==="refund")return route.fulfill({json:{...history,items:[{...item,state:"CANCELLED",refund_status:"SUCCEEDED",registration_state:"NONE",payment_verified:false,event_state:"CANCELLED"}]}});
   if(scenario==="foreign")return route.fulfill({json:{...history,identity_id:foreign,items:[{...item,title:"Чужой вебинар"}]}});
   if(scenario==="malformed")return route.fulfill({json:{...history,items:[{...item,refund_status:"REQUESTED"}]}});
   return route.fulfill({status:Number(scenario),json:{}});
  });
  await page.goto("/personal");
  const panel=page.getByRole("region",{name:"Мои платные мероприятия"});
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
  expect(reads).toBe(0);
  await panel.getByRole("button",{name:"Проверить мероприятия"}).click();
  await expect(panel.getByText("Подтверждена оплата и регистрация. Возможность входа проверяется отдельно.")).toBeVisible();
  await expect(panel.getByRole("link",{name:"Открыть исходный резерв"})).toHaveAttribute("href","/live-events/purchases/"+owner);
  const before=reads;changed=true;
  await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
  await expect.poll(()=>reads).toBeGreaterThan(before);
  await expect(panel.getByText("Подтверждена оплата и регистрация.",{exact:false})).toHaveCount(0);
  await expect(panel.getByRole("link",{name:"Открыть исходный резерв"})).toHaveCount(0);
  if(scenario==="refund"){
    await expect(panel.getByRole("link",{name:"Проверить исходный резерв и возврат"})).toHaveAttribute("href","/live-events/purchases/"+owner);
    await expect(panel.getByText("Возврат подтверждён банком.")).toBeVisible();
    await expect(panel.getByText("Подтверждённой регистрации нет.")).toBeVisible();
  }else if(scenario==="503"||scenario==="malformed"){
    await expect(panel.getByRole("link",{name:"Проверить исходный резерв и возврат"})).toHaveCount(0);
    await expect(panel.getByRole("alert")).toBeVisible();
    await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
  }else{
    await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
    await expect(panel).toHaveCount(0);
    await expect(page.getByText("Чужой вебинар")).toHaveCount(0);
  }
 });
}
