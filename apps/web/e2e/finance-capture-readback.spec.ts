import {test, expect} from "@playwright/test";

test("operator sees independently recorded bank observation, not a payment, and requires fresh MFA",async({page})=>{
 const id="00000000-0000-4000-8000-000000000101",order="00000000-0000-4000-8000-000000000102";
 let response=428;
 const owner="00000000-0000-4000-8000-000000000103";
 await page.route("**/v1/client/personal",r=>r.fulfill({json:{identity_id:owner,as_of:"2026-12-25T13:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]}}));
 await page.route("**/v1/finance/operations/discrepancies?limit=100",r=>r.fulfill({status:200,json:{items:[]}}));
 await page.route("**/v1/finance/mfa/verify",r=>{expect(r.request().postDataJSON().code).toBe("123456");response=200;return r.fulfill({status:204});});
 await page.route("**/v1/finance/operations/capture-attempts/*",r=>{
  expect(r.request().method()).toBe("GET");
  if(response!==200)return r.fulfill({status:response,json:{}});
  return r.fulfill({status:200,json:{operator_identity_id:owner,observation_schedule_state:"NOT_ELIGIBLE",attempt_id:id,order_id:order,attempt_state:"SENT",observed_at:"2026-12-25T13:00:00Z",amount_minor:20000,currency:"RUB",
   capture_proof:"NOT_PROVEN",observation_status:"BANK_CONFIRMED_AT_OBSERVATION",bank_observed_confirmed_at:"2026-12-25T12:50:00Z",observation_attempts:2}});
 });
 await page.goto("/finance/operations");
 const panel=page.getByRole("region",{name:"Доказательства банковской оплаты"}),button=panel.getByRole("button",{name:"Проверить доказательства оплаты"});
 await panel.getByLabel("ID попытки оплаты").fill(id);
 await button.click();
 await expect(panel.getByText("Подтвердите личность в общем блоке MFA", {exact:false})).toBeVisible();
 await page.getByLabel("Одноразовый код").fill("123456");
 await page.getByRole("button",{name:"Подтвердить второй фактор"}).click();
 await expect(page.getByText("Код принят.",{exact:false})).toBeVisible();
 await button.click();
 await expect(panel.getByText("Подписанное подтверждение оплаты отсутствует")).toBeVisible();
 await expect(panel.getByText("Банк подтвердил состояние при предыдущем опросе",{exact:false})).toBeVisible();
 await expect(panel.getByText("Подписанное подтверждение оплаты и запись учета сохранены")).toHaveCount(0);
 response=403;
 await button.click();
 await expect(panel.getByText("Доступ к доказательствам больше не подтверждён.")).toBeVisible();
 await expect(panel.getByText(order)).toHaveCount(0);
});
