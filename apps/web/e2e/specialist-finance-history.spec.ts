import {expect,test} from "@playwright/test";

// Browser-only acceptance against synthetic owner-scoped HTTP responses.
// PostgreSQL owner isolation and exact canonical evidence are tested in Go.
test("specialist sees consultation finance facts, pages, and clears stale session evidence",async({page})=>{
  const timestamp="2026-12-25T13:00:00Z";
  const id=(n:number)=>"00000000-0000-4000-8000-"+String(n).padStart(12,"0");
  const item=(n:number)=>({
    status:{order_id:id(n),currency:"RUB",total_amount_minor:20000,settlement_status:"NOT_INSTRUCTED",payout_status:"NOT_ELIGIBLE",reconciliation_outcome:"NOT_RECONCILED",discrepancy_status:"NONE",disputed_amount_minor:0,revenue_assurance:"BLOCK",revenue_reason_code:"PENDING",execution_owner:"EXTERNAL_PROVIDER"},
    order_snapshot_at:timestamp,order_commission_minor:"2000",order_commission_policy:"policy-v1",
    payment_state:"SENT",refund_state:"NOT_REQUESTED",confirmed_refund_minor:"0"
  });
  let authorized=true;
  const owner=id(999);
  await page.route("**/v1/client/personal",route=>route.fulfill({status:authorized?200:401,contentType:"application/json",body:JSON.stringify({identity_id:owner,as_of:timestamp,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]})}));
  const cursors:string[]=[];
  await page.route("**/v1/finance/specialist/orders?*",async route=>{
    const cursor=new URL(route.request().url()).searchParams.get("after")??"";
    cursors.push(cursor);
    if(!authorized){
      await route.fulfill({status:401,contentType:"application/json",body:"{}"});return;
    }
    const items=cursor?[item(21)]:Array.from({length:20},(_,i)=>item(i+1));
    await route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({
      identity_id:owner,scope:"SPECIALIST_CONSULTATIONS",observed_at:timestamp,items,...(cursor?{}:{next_cursor:id(20)})
    })});
  });
  await page.goto("/specialist");
  await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Расчёты и выплаты"}).click();
  const panel=page.getByRole("region",{name:"История расчётов по консультациям"});
  await expect(panel.getByRole("heading",{name:"Заказ "+id(1)})).toBeVisible();
  await expect(panel.getByText("Ожидает подтверждения").first()).toBeVisible();
  await expect(panel.getByText("Комиссия по условиям заказа").first()).toBeVisible();
  await panel.getByRole("button",{name:"Следующая"}).click();
  await expect(panel.getByRole("heading",{name:"Заказ "+id(21)})).toBeVisible();
  await expect(panel.getByRole("heading",{name:"Заказ "+id(1)})).toHaveCount(0);
  expect(cursors.at(-1)).toBe(id(20));
  expect(cursors.filter(cursor=>cursor===id(20))).toHaveLength(1);
  authorized=false;
  await panel.getByRole("button",{name:"Обновить историю"}).click();
  await expect(panel.getByRole("alert")).toContainText("Сессия не подтверждена");
  await expect(panel.getByRole("heading",{name:"Заказ "+id(21)})).toHaveCount(0);
});
