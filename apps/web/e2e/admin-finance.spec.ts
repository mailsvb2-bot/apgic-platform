import {expect,test} from "@playwright/test";

test("admin financial history uses owner API and separates currencies",async({page})=>{
 await page.route("**/v1/admin/overview",route=>route.fulfill({json:{users:2}}));
 await page.route("**/v1/admin/records/**",route=>route.fulfill({json:{items:[],next_cursor:""}}));
 await page.route("**/v1/admin/finance?*",route=>{
  const days=Number(new URL(route.request().url()).searchParams.get("days"));
  const c=(currency:string,amount:string)=>({currency,captured_minor:amount,refunded_minor:"0",net_capture_minor:amount,instructed_fee_minor:"0",captures:1,refunds:0,pending_payments:0,ambiguous_payments:0,pending_payment_minor:"0",pending_refunds:0,ambiguous_refunds:0,pending_refund_minor:"0",series:[{day:"2026-12-01",captured_minor:amount,refunded_minor:"0",instructed_fee_minor:"0"}]});
  return route.fulfill({json:{days,timezone:"UTC",observed_at:"2026-12-01T10:00:00Z",currencies:[c("RUB","12345"),c("JPY","321")],reconciliation:{runs:2,matched_results:days===7?0:1,mismatch_results:1,...(days!==90?{needs_recheck:2}:{}),open_discrepancies:1}}});
 });
 await page.goto("/admin");
 await page.getByRole("button",{name:"Финансы",exact:true}).click();
 const panel=page.getByRole("region",{name:"Финансовая аналитика"});
 await expect(panel).toBeVisible();
 const recheck=panel.getByText("Выплаты на перепроверку",{exact:true}).locator("..").locator("dd");
 await expect(recheck).toHaveText("2");
 const matched=panel.getByText("Актуальные совпадения за период",{exact:true}).locator("..").locator("dd");
 await expect(matched).toHaveText("1");
 await panel.getByLabel("Период").selectOption("7");
 await expect(matched).toHaveText("0");
 await expect(recheck).toHaveText("2");
 await expect(panel.getByText("123,45 RUB",{exact:true}).first()).toBeVisible();
 await panel.getByLabel("Валюта").selectOption("JPY");
 await expect(panel.getByText("321 JPY",{exact:true}).first()).toBeVisible();
 await expect(panel.getByText("123,45 RUB",{exact:true})).toHaveCount(0);
 const request=page.waitForRequest(r=>r.url().includes("/v1/admin/finance?days=90"));
 await panel.getByLabel("Период").selectOption("90");
 await request;
 // A mixed rollout with an older backend does not claim zero outstanding cases.
 await expect(recheck).toHaveText("—");
});
