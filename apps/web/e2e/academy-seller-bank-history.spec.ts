import {expect,test} from "@playwright/test";
const identity="11111111-1111-4111-8111-111111111111";
const order="22222222-2222-4222-8222-222222222222";
const course="33333333-3333-4333-8333-333333333333";
const foreign="44444444-4444-4444-8444-444444444444";
test("seller reads verified course sales without fabricated fiscal receipts or payout; foreign response is cleared",async({page})=>{
 let other=false,reads=0,mutations=0;
 const row={order_id:order,course_id:course,course_title:"Подтверждённый курс",ordered_at:"2026-01-01T10:00:00Z",currency:"RUB",amount_minor:12300,order_commission_minor:123,commission_policy_version:"v1",payment_state:"SUCCEEDED",captured_minor:12300,captured_at:"2026-01-01T10:05:00Z",refund_state:"SUCCEEDED",verified_refund_minor:12300,refund_confirmed_at:"2026-01-01T11:00:00Z",requires_reconciliation:false,fiscal_receipt_state:"NOT_VERIFIED",payout_state:"NOT_VERIFIED"};
 await page.route("**/v1/academy/**",async route=>{
  const req=route.request(),path=new URL(req.url()).pathname;let result:unknown={};
  if(req.method()!=="GET"){mutations++;return route.fulfill({status:409,json:{code:"UNEXPECTED_WRITE"}})}
  if(path==="/v1/academy/author/bank/orders"){reads++;result={identity_id:other?foreign:identity,scope:"ACADEMY_DIRECT_BANK",observed_at:"2026-01-01T11:01:00Z",orders:[{...row,course_title:other?"Чужой курс":row.course_title}]};}
  else if(path.endsWith("/courses")||path.endsWith("/my-courses"))result={courses:[]};
  else if(path.endsWith("/my-enrollments"))result={enrollments:[]};
  else if(path.endsWith("/course-access"))result={course_ids:[]};
  else if(path.endsWith("/certificates"))result={certificates:[]};
  else if(path.endsWith("/attempts"))result={attempts:[]};
  else if(path.endsWith("/cohorts"))result={cohorts:[]};
  else if(path==="/v1/academy/bank/orders")result={identity_id:identity,orders:[]};
  else if(path.endsWith("/author/report"))return route.fulfill({status:503,json:{code:"REPORT_UNAVAILABLE"}});
  return route.fulfill({json:result});
 });
 await page.goto("/academy?tab=reports");
 const panel=page.getByRole("region",{name:"История банковских продаж курсов"});
 await expect(panel.getByRole("heading",{name:row.course_title})).toBeVisible();
 await expect(panel.getByText("Подтверждённое списание: 123 ₽")).toBeVisible();
 await expect(panel.getByText("Возврат: подтверждено 123 ₽")).toBeVisible();
 await expect(panel.getByText("Фискальный чек: не подтверждён в APGIC. Выплата: нет подтверждённого доказательства.")).toBeVisible();
 await expect(panel.getByRole("link")).toHaveCount(0);
 other=true;
 await panel.getByRole("button",{name:"Обновить продажи"}).click();
 await expect.poll(()=>reads).toBeGreaterThan(1);
 await expect(panel.getByText(row.course_title)).toHaveCount(0);
 await expect(panel.getByText("Чужой курс")).toHaveCount(0);
 expect(mutations).toBe(0);
});
