import {expect,test} from "@playwright/test";
const identity="10000000-0000-0000-0000-000000000001";
const id=(n:number)=>"20000000-0000-0000-0000-"+String(n).padStart(12,"0");
const asOf=new Date().toISOString();
const starts=new Date(Date.now()+72*3600000).toISOString(),ends=new Date(Date.parse(starts)+3600000).toISOString();
const row=(n:number,state:"HELD"|"CONFIRMED"="HELD")=>({booking_id:id(n),state,starts_at:starts,ends_at:ends,specialist_name:"Специалист "+n,specialist_profession:"PSYCHOLOGIST"});
const first=Array.from({length:30},(_,i)=>row(i+1));
const later=row(31,"CONFIRMED");
const view={identity_id:identity,as_of:asOf,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:first,history:[],requests:[],next_upcoming_cursor:"exact-anchor"};
async function cabinet(page:import("@playwright/test").Page,initial:Omit<typeof view,"next_upcoming_cursor">&{next_upcoming_cursor?:string}=view){
 await page.route("**/v1/client/personal",r=>r.fulfill({json:initial}));
 await page.route("**/v1/client/waitlist",r=>r.fulfill({json:{identity_id:identity,entries:[]}}));
 await page.route("**/v1/academy/bank/orders",r=>r.fulfill({json:{identity_id:identity,orders:[]}}));
}
test("later upcoming consultation remains visible after scoped 404 exact revalidation",async({page})=>{
 await cabinet(page);let pages=0,exact=0;
 await page.route("**/v1/client/personal/upcoming/confirmed-owner?**",r=>{
  pages++;expect(r.request().headers()["x-client-personal-identity"]).toBe(identity);
  expect(new URL(r.request().url()).searchParams.get("after")).toBe("exact-anchor");
  return r.fulfill({json:{identity_id:identity,as_of:asOf,items:[later]}});
 });
 await page.route("**/v1/client/personal/upcoming/"+later.booking_id+"/confirmed-owner",r=>{
  exact++;expect(r.request().headers()["x-client-personal-identity"]).toBe(identity);
  return r.fulfill({json:{identity_id:identity,as_of:asOf,item:later}});
 });
 await page.route("**/v1/bookings/"+later.booking_id+"/reschedule-requests",r=>r.fulfill({status:404,json:{}}));
 await page.goto("/personal");const list=page.getByRole("region",{name:"Предстоящие записи"});
 const link=list.locator("a[href='/bookings/"+later.booking_id+"']");
 await expect(link).toHaveCount(0);
 await list.getByRole("button",{name:"Показать следующие записи"}).click();
 await expect(link).toBeVisible();
 await list.getByRole("button",{name:"Перенести консультацию / предложения"}).click();
 await expect.poll(()=>exact).toBeGreaterThan(0);
 await expect(link).toBeVisible();expect(pages).toBe(1);
});
test("legacy full upcoming snapshot refresh replaces cancelled rows without discarding preferences",async({page})=>{
 await cabinet(page,{...view,next_upcoming_cursor:undefined});
 let reads=0;
 await page.route("**/v1/client/personal/upcoming/confirmed-owner",r=>{
  reads++;return r.fulfill({json:{identity_id:identity,as_of:asOf,items:[row(31)]}});
 });
 await page.goto("/personal");const list=page.getByRole("region",{name:"Предстоящие записи"});
 await expect(list.getByText("Специалист 1",{exact:true})).toBeVisible();
 await page.getByRole("textbox",{name:"Как к вам обращаться"}).fill("Несохранённый черновик");
 await list.getByRole("button",{name:"Проверить все предстоящие записи"}).click();
 await expect(list.getByText("Специалист 31",{exact:true})).toBeVisible();
 await expect(list.getByText("Специалист 1",{exact:true})).toHaveCount(0);
 await expect(list.getByRole("button",{name:"Проверить все предстоящие записи"})).toHaveCount(0);
 await expect(page.getByRole("textbox",{name:"Как к вам обращаться"})).toHaveValue("Несохранённый черновик");
 expect(reads).toBe(1);
});
test("moved or cancelled cursor refreshes only the first upcoming page",async({page})=>{
 await cabinet(page);let reads:string[]=[];
 await page.route("**/v1/client/personal/upcoming/confirmed-owner",r=>{
  reads.push("");return r.fulfill({json:{identity_id:identity,as_of:asOf,items:[row(32)]}});
 });
 await page.route("**/v1/client/personal/upcoming/confirmed-owner?**",r=>{
  reads.push(new URL(r.request().url()).searchParams.get("after")??"");
  return r.fulfill({status:409,json:{}});
 });
 await page.goto("/personal");const list=page.getByRole("region",{name:"Предстоящие записи"});
 await page.getByRole("textbox",{name:"Как к вам обращаться"}).fill("Несохранённый черновик");
 await list.getByRole("button",{name:"Показать следующие записи"}).click();
 await expect(list.getByText("Специалист 32",{exact:true})).toBeVisible();
 await expect(page.getByRole("textbox",{name:"Как к вам обращаться"})).toHaveValue("Несохранённый черновик");
 expect(reads).toEqual(["exact-anchor",""]);
});
