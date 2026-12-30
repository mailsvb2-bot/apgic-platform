import {expect,test} from "@playwright/test";
const owner="88888888-8888-4888-8888-888888888888";
const enrollment={identity_id:owner,id:"44444444-4444-4444-8444-444444444444",version_id:"33333333-3333-4333-8333-333333333333",course_id:"11111111-1111-4111-8111-111111111111",course_title:"Учебный курс",version_no:2,state:"ACTIVE",access_state:"ACTIVE"};
const lesson={id:"55555555-5555-4555-8555-555555555555",module_id:"66666666-6666-4666-8666-666666666666",title:"Урок",kind:"READING",ordinal:1,body:"Прочитанный материал",available:true};
const completePath=`/v1/academy/enrollments/${enrollment.id}/lessons/${lesson.id}/complete/confirmed-owner`;
for(const scenario of ["lost","exact","stale","old-node","old-node-redirect","revoked"] as const){
 test("lesson progress confirmed by current signed readback: "+scenario,async({page})=>{
  let done=false,posts=0,legacy=0;
  await page.route("**/v1/academy/**",async route=>{
   const url=new URL(route.request().url()),path=url.pathname;let data:unknown={};
   if(path==="/v1/academy/courses"||path==="/v1/academy/my-courses")data={courses:[]};
   else if(path==="/v1/academy/my-enrollments"){
    const revoked=done&&scenario==="revoked";
    data={identity_id:owner,enrollments:[{...enrollment,access_state:revoked?"REVOKED":"ACTIVE"}],...(url.searchParams.has("selected")?{progress:revoked?{action:"ACCESS_REVOKED",total:0,completed:0}:done?{action:"COMPLETE_COURSE",total:1,completed:1}:{action:"CONTINUE_LESSON",total:1,completed:0,next_lesson_id:lesson.id}}:{})};
   }else if(path.endsWith("/attempts"))data={attempts:[]};
   else if(path.endsWith("/appeals"))data={appeals:[]};
   else if(path==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
   else if(path.endsWith("/cohorts"))data={cohorts:[]};
   else if(path==="/v1/academy/me/course-access")data={course_ids:[enrollment.course_id]};
   else if(path==="/v1/academy/me/certificates")data={identity_id:owner,certificates:[]};
   else if(path==="/v1/academy/bank/orders")data={identity_id:owner,orders:[]};
   else if(path.endsWith("/learn"))data={lessons:[{...lesson,...(done?{completed:true}:{})}]};
   else if(path===completePath||path===completePath.replace("/confirmed-owner","")){
    if(path===completePath){posts++;expect(route.request().headers()["x-academy-identity"]).toBe(owner);}
    else legacy++;
    if(scenario==="old-node")return route.fulfill({status:404,json:{code:"NOT_FOUND"}});
    if(scenario==="old-node-redirect")return route.fulfill({status:307,headers:{location:completePath.replace("/confirmed-owner","")}});
    if(scenario!=="stale")done=true;
    if(scenario==="lost")return route.abort("connectionreset");
    return route.fulfill({status:200,json:{state:"COMPLETED"}});
   }else throw Error("unmocked academy path: "+path);
   return route.fulfill({status:200,json:data});
  });
  await page.goto("/academy?tab=learning");
  await page.getByRole("button",{name:"Продолжить",exact:true}).click();
  await expect(page.getByRole("heading",{name:"Прохождение курса"})).toBeVisible();
  await page.getByRole("button",{name:"Отметить выполнение"}).click();
  if(scenario==="lost"||scenario==="exact"){
   await expect(page.getByText("Чтение подтверждено.",{exact:true})).toBeVisible();
   await expect(page.getByText("Выполнено уроков: 1 из 1.",{exact:true})).toBeVisible();
   await expect(page.getByRole("button",{name:"Отметить выполнение"})).toBeDisabled();
  }else if(scenario==="revoked"){
   await expect(page.getByText("Прочитанный материал",{exact:true})).toHaveCount(0);
  }else{
   await expect(page.getByText("Завершение урока ещё не подтверждено сервером.",{exact:true})).toBeVisible();
   await expect(page.getByText("Выполнено уроков: 0 из 1.",{exact:true})).toBeVisible();
  }
  expect(posts).toBe(1);expect(legacy).toBe(0);
 });
}
