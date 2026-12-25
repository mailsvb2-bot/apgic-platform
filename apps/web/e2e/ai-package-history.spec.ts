import {expect,test} from "@playwright/test";

// Browser-only acceptance against a synthetic verified package response.
// Native PostgreSQL tests prove the actual reservation and consumption owner.
test("personal package shows service units and clears history on session loss",async({page})=>{
 const id="00000000-0000-4000-8000-000000000001";
 let authorized=true,owner=id;
 await page.route("**/v1/client/personal",route=>route.fulfill({json:{identity_id:owner,as_of:"2026-12-25T13:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]}}));
 await page.route("**/v1/finance/ai-packages?*",async route=>{
  if(!authorized){await route.fulfill({status:401,contentType:"application/json",body:"{}"});return;}
  await route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({
   scope:"VERIFIED_AI_SESSION_PACKAGES",identity_id:id,checkout_state:"STORE_CHECKOUT_UNAVAILABLE",observed_at:"2026-12-25T13:00:00Z",
   items:[{entitlement_id:id,product_id:"00000000-0000-4000-8000-000000000002",order_id:"00000000-0000-4000-8000-000000000003",amount_minor:10000,currency:"RUB",store_method:"APPLE_IAP",verified_at:"2026-12-25T12:00:01Z",captured_at:"2026-12-25T12:00:00Z",
    valid_until:"2026-12-26T12:00:00Z",state:"ACTIVE",purchased_units:3,reserved_units:1,consumed_units:1,available_units:1}]
  })});
 });
 await page.goto("/personal");
 const panel=page.getByRole("region",{name:"Пакеты ИИ-сессий"});
 await panel.getByRole("button",{name:"Проверить пакеты"}).click();
 await expect(panel.getByText("Приобретено сессий")).toBeVisible();
 await expect(panel.getByText("Ожидает запуска")).toBeVisible();
 await expect(panel.getByText("Доступно",{exact:true})).toBeVisible();
 await expect(panel.getByRole("heading",{name:"Пакет 00000000-0000-4000-8000-000000000002"})).toBeVisible();
 await expect(panel.getByText("Исходный заказ:",{exact:false})).toContainText("100,00 RUB");
 owner="00000000-0000-4000-8000-000000000099";
 await panel.getByRole("button",{name:"Проверить пакеты"}).click();
 await expect(panel.getByRole("alert")).toContainText("Сессия не подтверждена");
 await expect(panel.getByText("Исходный заказ:",{exact:false})).toHaveCount(0);
 owner=id;authorized=false;
 await panel.getByRole("button",{name:"Проверить пакеты"}).click();
 await expect(panel.getByRole("alert")).toContainText("Сессия не подтверждена");
 await expect(panel.getByText("Приобретено сессий")).toHaveCount(0);
});
