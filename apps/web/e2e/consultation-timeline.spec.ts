import {expect,test} from "@playwright/test";

test("consultation timeline rejects stale private history and incorrect acknowledgments",async({page})=>{
 const booking="00000000-0000-4000-8000-000000000650";
 const time="2026-01-02T03:04:05Z";
 const timeline={booking_id:booking,booking_state:"CONFIRMED",consultation_state:"TECHNICAL_FAILURE",requires_followup:true,
  facts:[{fact_type:"TECHNICAL_FAILURE",role:"SYSTEM",evidence_ref:"not-for-ui",occurred_at:time}],
  recovery:[{action:"RESCHEDULE",reason_code:"private-reason-not-for-ui",decided_at:time}]};
 await page.route("**/v1/consultations/"+booking+"/ready",r=>r.fulfill({status:404,body:"{}"}));
 await page.route("**/v1/consultations/"+booking+"/result",r=>r.fulfill({status:404,body:"{}"}));
 let reads=0,release=()=>{},received=()=>{};
 const delayed=new Promise<void>(r=>{release=r}),waiting=new Promise<void>(r=>{received=r});
 await page.route("**/v1/consultations/"+booking+"/timeline",async route=>{
  expect(route.request().method()).toBe("GET");
  reads++;
  if(reads===2){received();await delayed;}
  if(reads===3)return route.fulfill({status:403,body:"{}"});
  return route.fulfill({status:200,json:reads===4?{...timeline,booking_id:"wrong-booking"}:timeline});
 });
 await page.goto("/specialist/consultations/"+booking);
 const panel=page.getByRole("region",{name:"Хронология сеанса"});
 const button=panel.getByRole("button",{name:"Проверить историю сеанса"});
 await button.click();
 await expect(panel.getByText("Технический сбой подтверждён",{exact:false})).toBeVisible();
 const recoveryItem=panel.getByRole("listitem").filter({hasText:/: Перенос$/});
 await expect(recoveryItem).toBeVisible();
 await expect(panel.getByText("private-reason-not-for-ui",{exact:false})).toHaveCount(0);
 await expect(panel.getByText("Статус сеанса:",{exact:false})).toContainText("Технический сбой");
 await expect(panel.getByText("not-for-ui",{exact:false})).toHaveCount(0);
 await button.click();await waiting;
 await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
 release();await expect(button).toBeVisible();
 await button.click();await expect(panel.getByRole("alert")).toHaveText("Для просмотра истории требуется повторный вход.");
 await expect(panel.getByText("Технический сбой подтверждён",{exact:false})).toHaveCount(0);
 await button.click();await expect(panel.getByRole("alert")).toHaveText("Не удалось проверить историю на сервере. Повторите запрос.");
 await expect(recoveryItem).toHaveCount(0);
 await expect(panel.getByText("private-reason-not-for-ui",{exact:false})).toHaveCount(0);
});
