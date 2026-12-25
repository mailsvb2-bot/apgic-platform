import {expect,test} from "@playwright/test";

// Browser-only UI acceptance with a synthetic owner result, no store calls.
test("personal subscription hold is visible and session loss clears billing management",async({page})=>{
 const id="00000000-0000-4000-8000-000000000001";
 let authorized=true;
 await page.route("**/v1/finance/subscriptions?*",async route=>{
  if(!authorized){await route.fulfill({status:401,contentType:"application/json",body:"{}"});return;}
  await route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({
   scope:"EXTERNAL_STORE_SUBSCRIPTIONS",observed_at:"2026-12-25T13:00:00Z",
   items:[{entitlement_id:id,product_ref:"catalog/subscription",access_state:"HOLD",access_allowed:false,
    purchase_recorded_at:"2026-12-25T12:00:00Z",provider_observed_at:"2026-12-25T12:30:00Z",period_end_known:false,
    management:{entitlement_id:id,action:"MANAGE_EXTERNALLY",management_target:"https://apps.apple.com/account/subscriptions",billing_cancelled_by_apgic:false,reason_code:"EXTERNAL_STORE_MANAGEMENT_AVAILABLE"}}]
  })});
 });
 await page.goto("/personal");
 const panel=page.getByRole("region",{name:"Подписки в магазинах приложений"});
 await panel.getByRole("button",{name:"Проверить подписки"}).click();
 await expect(panel.getByText("Доступ приостановлен (удержание оплаты). Право по подписке: не действует.")).toBeVisible();
 await expect(panel.getByText("Срок окончания: неизвестен.")).toBeVisible();
 await expect(panel.getByRole("link",{name:"Управлять подпиской в магазине"})).toHaveAttribute("href","https://apps.apple.com/account/subscriptions");
 authorized=false;
 await panel.getByRole("button",{name:"Проверить подписки"}).click();
 await expect(panel.getByRole("alert")).toContainText("Сессия не подтверждена");
 await expect(panel.getByText("catalog/subscription")).toHaveCount(0);
 await expect(panel.getByRole("link",{name:"Управлять подпиской в магазине"})).toHaveCount(0);
});
