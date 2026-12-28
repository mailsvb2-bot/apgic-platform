import {expect,test,type Page} from "@playwright/test";
const owner="00000000-0000-0000-0000-000000000001";
const foreign="00000000-0000-0000-0000-000000000002";
const id=(n:number)=>"00000000-0000-0000-0000-"+n.toString(16).padStart(12,"0");
const courses=Array.from({length:101},(_,i)=>({id:id(i+20),product_id:id(i+500),version_id:id(i+300),version_no:1,author_id:owner,title:i===100?"Самый ранний черновик":"Черновик "+i,description:"Материал",state:"DRAFT"}));
const oldest=courses.at(-1)!;
async function setup(page:Page){
 let writes=0,exact=0,continuations=0,switched=false;
 await page.route("**/v1/academy/**",async route=>{
  const req=route.request(),url=new URL(req.url()),p=url.pathname;
  let status=200,data:unknown={};
  if(req.method()!=="GET"){writes++;status=500;}
  else if(p==="/v1/academy/my-courses"){
   if(url.searchParams.has("selected")){
    exact++;expect(req.headers()["x-academy-identity"]).toBe(owner);
    expect(url.searchParams.get("selected")).toBe(oldest.id);
    data={identity_id:owner,courses:[oldest]};
   }else if(url.searchParams.has("after")){
    continuations++;expect(req.headers()["x-academy-identity"]).toBe(owner);
    expect(url.searchParams.get("after")).toBe(courses[99].id);
    if(switched){status=403;data={code:"ACADEMY_DENIED"};}
    else data={identity_id:owner,courses:[oldest]};
   }else data={identity_id:owner,courses:courses.slice(0,100),next_cursor:courses[99].id};
  }else if(p==="/v1/academy/courses")data={courses:[]};
  else if(p==="/v1/academy/my-enrollments")data={identity_id:owner,enrollments:[]};
  else if(p==="/v1/academy/review/attempts")data={attempts:[]};
  else if(p==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  else if(p==="/v1/academy/author/cohorts")data={cohorts:[]};
  else if(p==="/v1/academy/me/course-access")data={course_ids:[]};
  else if(p==="/v1/academy/me/certificates")data={identity_id:owner,certificates:[]};
  else if(p===`/v1/academy/courses/${oldest.id}/versions/${oldest.version_id}/outline`)data={state:"DRAFT",version_id:oldest.version_id,modules:[],lessons:[]};
  else if(p.endsWith("/rights/original"))data={confirmed:false,provenance_ref:""};
  else {status=404;data={code:"UNMOCKED"};}
  await route.fulfill({status,contentType:"application/json",body:JSON.stringify(data)});
 });
 return {writes:()=>writes,exact:()=>exact,continuations:()=>continuations,switchOwner:()=>{switched=true;}};
}
test("owner can page to the older course without creating another draft",async({page})=>{
 const state=await setup(page);await page.goto("/academy?tab=courses");
 await expect(page.getByRole("heading",{name:"Ваши курсы"})).toBeVisible();
 await expect(page.getByRole("heading",{name:"Самый ранний черновик"})).toHaveCount(0);
 await page.getByRole("button",{name:"Следующие курсы"}).click();
 await expect(page.getByRole("heading",{name:"Самый ранний черновик"})).toBeVisible();
 await page.getByRole("button",{name:"Предыдущие курсы"}).click();
 await expect(page.getByRole("heading",{name:"Черновик 0",exact:true})).toBeVisible();
 expect(state.continuations()).toBeGreaterThan(0);expect(state.writes()).toBe(0);
 state.switchOwner();await page.getByRole("button",{name:"Следующие курсы"}).click();
 await expect(page.getByRole("heading",{name:"Черновик 0",exact:true})).toHaveCount(0);
 await expect(page.getByRole("heading",{name:"Самый ранний черновик"})).toHaveCount(0);
});
test("exact deep link reads an old owner course beyond first page",async({page})=>{
 const state=await setup(page);await page.goto(`/academy?tab=courses&course_id=${oldest.id}&version_id=${oldest.version_id}`);
 await expect(page.getByRole("heading",{name:"Самый ранний черновик",exact:true})).toBeVisible();
 expect(state.exact()).toBeGreaterThan(0);expect(state.writes()).toBe(0);
});
