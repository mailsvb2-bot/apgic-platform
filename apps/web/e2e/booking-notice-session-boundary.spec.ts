import {test,expect} from "@playwright/test";
const identity="00000000-0000-4000-8000-000000000001";
const now="2026-12-26T12:00:00Z";
const personal={identity_id:identity,as_of:now,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
const endpoint="**/v1/client/booking-notices";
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
 await page.route(endpoint,r=>{reads++;return r.fulfill({json:{identity_id:identity,items:[],truncated:false}})});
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
