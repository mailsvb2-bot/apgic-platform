import {test,expect} from "@playwright/test";
const identity="00000000-0000-4000-8000-000000000001";
const now="2026-12-26T12:00:00Z";
const personal={identity_id:identity,as_of:now,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
const endpoint="**/v1/client/booking-notices/history?**";
async function cabinet(page:import("@playwright/test").Page){
 await page.route("**/v1/client/personal",r=>r.fulfill({json:personal}));
 await page.route("**/v1/client/waitlist",r=>r.fulfill({json:{entries:[]}}));
 await page.route("**/v1/academy/bank/orders",r=>r.fulfill({json:{identity_id:identity,orders:[]}}));
}
test("optional booking history never invalidates an unopened signed cabinet",async({page})=>{
 await page.clock.install();await cabinet(page);let reads=0;
 await page.route(endpoint,r=>{reads++;return r.fulfill({status:401,json:{}})});
 await page.goto("/personal");const panel=page.getByRole("region",{name:"История уведомлений о записях"});
 await expect(panel.getByRole("button",{name:"Обновить уведомления"})).toBeVisible();
 await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
 await page.evaluate(()=>{window.dispatchEvent(new Event("focus"));document.dispatchEvent(new Event("visibilitychange"));});
 await page.clock.fastForward(6000);
 expect(reads).toBe(0);
 await panel.getByRole("button",{name:"Обновить уведомления"}).click();
 await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
 expect(reads).toBe(1);
 await expect(panel).toHaveCount(0);
});
test("explicit booking history closes on session event and requires new user action",async({page})=>{
 await cabinet(page);let reads=0;
 await page.route(endpoint,r=>{reads++;return r.fulfill({json:{identity_id:identity,role:"CLIENT",items:[]}})});
 await page.goto("/personal");const panel=page.getByRole("region",{name:"История уведомлений о записях"});
 await panel.getByRole("button",{name:"Обновить уведомления"}).click();
 await expect(panel.getByText("Нет уведомлений о записях в показанной истории.")).toBeVisible();
 expect(reads).toBe(1);
 await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
 await expect(panel.getByText("Нет уведомлений о записях в показанной истории.")).toHaveCount(0);
 await expect(panel.getByRole("button",{name:"Обновить уведомления"})).toBeVisible();
 expect(reads).toBe(1);
 await panel.getByRole("button",{name:"Обновить уведомления"}).click();
 await expect(panel.getByText("Нет уведомлений о записях в показанной истории.")).toBeVisible();
 expect(reads).toBe(2);
});

test("signed booking notice history pages historical waitlist without reviving an offer",async({page})=>{
 await cabinet(page);
 const id=(n:number)=>"00000000-0000-4000-8000-"+String(n).padStart(12,"0");
 const make=(n:number)=>({notice_id:id(n),subject_id:id(n+1000),subject_kind:"WAITLIST",purpose:"WAITLIST_AVAILABLE",recipient_role:"CLIENT",created_at:now,deliveries:[]});
 const first=Array.from({length:50},(_,i)=>make(100-i)),last=make(50);
 let legacyReads=0;const observed:string[]=[];
 await page.route("**/v1/client/booking-notices",r=>{legacyReads++;return r.fulfill({status:500});});
 await page.route(endpoint,r=>{
  expect(r.request().headers()["x-booking-notice-identity"]).toBe(identity);
  const q=new URL(r.request().url()).searchParams;
  expect(q.get("role")).toBe("CLIENT");
  const after=q.get("after")??"";observed.push(after);
  return r.fulfill({json:after?{identity_id:identity,role:"CLIENT",items:[last]}:{identity_id:identity,role:"CLIENT",items:first,next_cursor:first.at(-1)!.notice_id}});
 });
 await page.goto("/personal");const panel=page.getByRole("region",{name:"История уведомлений о записях"});
 await panel.getByRole("button",{name:"Обновить уведомления"}).click();
 await expect(panel.getByText("Страница 1",{exact:true})).toBeVisible();
 await panel.getByRole("button",{name:"Более ранние уведомления"}).click();
 await expect(panel.getByText("Страница 2",{exact:true})).toBeVisible();
 await expect(panel.getByText("История листа ожидания. Наличие времени сейчас не подтверждено.")).toBeVisible();
 await expect(panel.getByRole("button",{name:"Принять время"})).toHaveCount(0);
 await panel.getByRole("button",{name:"Более новые уведомления"}).click();
 await expect(panel.getByText("Страница 1",{exact:true})).toBeVisible();
 expect(observed.slice(0,3)).toEqual(["",first.at(-1)!.notice_id,""]);expect(legacyReads).toBe(0);
});

for(const status of [404,307] as const){
 test(`strict notice history rejects old-node ${status} without a legacy read`,async({page})=>{
  await cabinet(page);let strictReads=0,legacyReads=0;
  await page.route("**/v1/client/booking-notices",r=>{legacyReads++;return r.fulfill({status:200,json:{identity_id:identity,items:[],truncated:false}})});
  await page.route(endpoint,r=>{
   strictReads++;expect(r.request().headers()["x-booking-notice-identity"]).toBe(identity);
   return status===307?r.fulfill({status,headers:{location:"/v1/client/booking-notices"}}):r.fulfill({status,json:{}});
  });
  await page.goto("/personal");const panel=page.getByRole("region",{name:"История уведомлений о записях"});
  await panel.getByRole("button",{name:"Обновить уведомления"}).click();
  await expect(panel.getByRole("alert")).toContainText("Не удалось подтвердить историю");
  await expect(panel.getByText("Страница 1",{exact:true})).toHaveCount(0);
  expect(strictReads).toBe(1);expect(legacyReads).toBe(0);
 });
}
test("history rechecks the exact owner before rendering after account switch",async({page})=>{
 await cabinet(page);let switched=false,ownerChecks=0,historyReads=0;
 await page.route("**/v1/client/personal",r=>{
  const expected=r.request().headers()["x-client-personal-identity"];
  if(expected){expect(expected).toBe(identity);ownerChecks++;if(switched)return r.fulfill({status:403,json:{}});}
  return r.fulfill({json:personal});
 });
 await page.route(endpoint,r=>{
  historyReads++;switched=true;
  return r.fulfill({json:{identity_id:identity,role:"CLIENT",items:[{notice_id:"00000000-0000-4000-8000-000000000011",subject_id:"00000000-0000-4000-8000-000000000012",subject_kind:"WAITLIST",purpose:"WAITLIST_AVAILABLE",recipient_role:"CLIENT",created_at:now,deliveries:[]}]}});
 });
 await page.goto("/personal");const panel=page.getByRole("region",{name:"История уведомлений о записях"});
 await panel.getByRole("button",{name:"Обновить уведомления"}).click();
 await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
 await expect(page.getByText("Ранее найдено подходящее время",{exact:true})).toHaveCount(0);
 expect(ownerChecks).toBe(2);expect(historyReads).toBe(1);
});
