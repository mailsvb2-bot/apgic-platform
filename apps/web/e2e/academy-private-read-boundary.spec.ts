import {expect,test} from "@playwright/test";

const draft={id:"11111111-1111-4111-8111-111111111111",product_id:"22222222-2222-4222-8222-222222222222",version_id:"33333333-3333-4333-8333-333333333333",version_no:1,title:"Мой личный курс",description:"",state:"DRAFT"};
const enrollment={id:"44444444-4444-4444-8444-444444444444",version_id:draft.version_id,course_id:draft.id,course_title:"Моё обучение",version_no:1,state:"ACTIVE",access_state:"ACTIVE"};
const lesson={id:"55555555-5555-4555-8555-555555555555",module_id:"66666666-6666-4666-8666-666666666666",title:"Личный материал",kind:"READING",ordinal:1,body:"Привилегированное содержание",available:true};

test("a slow public catalog cannot block an independently confirmed private author editor",async({page})=>{
 let releaseCatalog!:()=>void;
 const catalogGate=new Promise<void>(resolve=>{releaseCatalog=resolve});
 await page.route("**/v1/academy/**",async route=>{
  const path=new URL(route.request().url()).pathname;
  let data:unknown={};
  if(path==="/v1/academy/courses"){await catalogGate;data={courses:[]};}
  else if(path==="/v1/academy/my-courses")data={courses:[draft]};
  else if(path==="/v1/academy/my-enrollments")data={enrollments:[]};
  else if(path==="/v1/academy/review/attempts")data={attempts:[]};
  else if(path==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  else if(path==="/v1/academy/author/cohorts")data={cohorts:[]};
  else if(path==="/v1/academy/me/course-access")data={course_ids:[]};
  else if(path==="/v1/academy/me/certificates")data={certificates:[]};
  else if(path==="/v1/academy/bank/orders"){expect(route.request().method()).toBe("GET");data={identity_id:"88888888-8888-4888-8888-888888888888",orders:[]};}
  else if(path.endsWith("/outline"))data={state:"DRAFT",version_id:draft.version_id,modules:[],lessons:[]};
  else if(path.endsWith("/rights/original"))data={confirmed:false,provenance_ref:""};
  else throw Error("unmocked academy path: "+path);
  await route.fulfill({status:200,json:data});
 });
 try{
  await page.goto("/academy?tab=courses&course_id="+draft.id+"&version_id="+draft.version_id);
  await expect(page.getByRole("heading",{name:draft.title,exact:true})).toBeVisible({timeout:4000});
 }finally{releaseCatalog();}
});

for(const change of ["REVOKED","WRONG_VERSION","MISSING_VERSION","FOREIGN_OWNER"] as const) test(`exact enrollment ${change} during lesson read never exposes old private lessons`,async({page})=>{
 const owner="88888888-8888-4888-8888-888888888888",foreign="99999999-9999-4999-8999-999999999999";
 const nextVersion="77777777-7777-4777-8777-777777777777",newLesson={...lesson,id:"77777777-7777-4777-8777-777777777778",body:"Новое подтверждённое содержание"};
 let changed=false,selectedReads=0,learnReads=0;
 await page.route("**/v1/academy/**",async route=>{
  const url=new URL(route.request().url()),path=url.pathname;
  let data:unknown={};
  if(path==="/v1/academy/courses"||path==="/v1/academy/my-courses")data={courses:[]};
  else if(path==="/v1/academy/my-enrollments"){
   const selected=url.searchParams.get("selected");
   if(selected){
    expect(selected).toBe(enrollment.id);expect(route.request().headers()["x-academy-identity"]).toBe(owner);selectedReads++;
   }
   const observedOwner=changed&&change==="FOREIGN_OWNER"?foreign:owner;
   const revoked=changed&&change==="REVOKED",updated=changed&&change==="WRONG_VERSION";
   const row={...enrollment,identity_id:observedOwner,access_state:revoked?"REVOKED":"ACTIVE",version_id:updated?nextVersion:changed&&change==="MISSING_VERSION"?undefined:enrollment.version_id,version_no:updated?2:enrollment.version_no};
   data={identity_id:observedOwner,enrollments:[row],...(selected?{progress:revoked?{action:"ACCESS_REVOKED",total:0,completed:0}:{action:"CONTINUE_LESSON",total:1,completed:0,next_lesson_id:updated?newLesson.id:lesson.id}}:{})};
  }
  else if(path==="/v1/academy/review/attempts")data={attempts:[]};
  else if(path==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  else if(path==="/v1/academy/author/cohorts"||path.endsWith("/cohorts"))data={cohorts:[]};
  else if(path==="/v1/academy/me/course-access")data={course_ids:changed?[]:[draft.id]};
  else if(path==="/v1/academy/me/certificates")data={certificates:[]};
  else if(path==="/v1/academy/bank/orders"){expect(route.request().method()).toBe("GET");data={identity_id:owner,orders:[]};}
  else if(path.endsWith("/learn")){learnReads++;data={lessons:[learnReads===1?lesson:newLesson]};changed=true;}
  else if(path.endsWith("/attempts"))data={attempts:[]};
  else if(path.endsWith("/appeals"))data={appeals:[]};
  else throw Error("unmocked academy path: "+path);
  await route.fulfill({status:200,json:data});
 });
 await page.goto("/academy?tab=learning");
 const open=page.getByRole("button",{name:"Продолжить",exact:true});
 await expect(open).toBeEnabled();
 // Observe even a short insertion, not merely the DOM after the read closes.
 await page.evaluate(body=>{
  const state={observed:false};Object.assign(window,{__oldAcademyBody:state});
  const observer=new MutationObserver(records=>{for(const r of records){
   if(Array.from(r.addedNodes).some(n=>(n.textContent??"").includes(body))||
     r.type==="characterData"&&(r.target.textContent??"").includes(body))state.observed=true;
  }});observer.observe(document.body,{childList:true,subtree:true,characterData:true});
 },lesson.body);
 await open.click();
 await expect.poll(()=>selectedReads).toBe(2);
 if(change==="REVOKED"){
  await expect(page.getByText("доступ REVOKED")).toBeVisible();
  await expect(open).toBeDisabled();
 }else if(change==="WRONG_VERSION"){
  await expect(page.getByText(/версия 2 · ACTIVE/)).toBeVisible();
  await expect(open).toBeEnabled();
 }else await expect(open).toHaveCount(0);
 await expect(page.getByText(lesson.body,{exact:true})).toHaveCount(0);
 await expect(page.getByRole("heading",{name:"Прохождение курса"})).toHaveCount(0);
 expect(learnReads).toBe(1);
 expect(await page.evaluate(()=>((window as unknown as {__oldAcademyBody:{observed:boolean}}).__oldAcademyBody).observed)).toBe(false);
 if(change==="WRONG_VERSION"){
  // A new version is opened only by explicit learner action, not by the
  // post-read replacement status.
  await open.click();
  await expect(page.getByText(newLesson.body,{exact:true})).toBeVisible();
  await expect(page.getByText(lesson.body,{exact:true})).toHaveCount(0);
  expect(learnReads).toBe(2);
 }
});

test("navigation away from a delayed learner read cannot reopen its private content",async({page})=>{
 let releaseLearn!:()=>void;
 const gate=new Promise<void>(resolve=>{releaseLearn=resolve});
 let learnStarted!:()=>void;
 const started=new Promise<void>(resolve=>{learnStarted=resolve});
 await page.route("**/v1/academy/**",async route=>{
  const path=new URL(route.request().url()).pathname;
  let data:unknown={};
  if(path==="/v1/academy/courses"||path==="/v1/academy/my-courses")data={courses:[]};
  else if(path==="/v1/academy/my-enrollments")data={enrollments:[enrollment]};
  else if(path==="/v1/academy/review/attempts")data={attempts:[]};
  else if(path==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  else if(path==="/v1/academy/author/cohorts"||path.endsWith("/cohorts"))data={cohorts:[]};
  else if(path==="/v1/academy/me/course-access")data={course_ids:[draft.id]};
  else if(path==="/v1/academy/me/certificates")data={certificates:[]};
  else if(path==="/v1/academy/bank/orders"){expect(route.request().method()).toBe("GET");data={identity_id:"88888888-8888-4888-8888-888888888888",orders:[]};}
  else if(path.endsWith("/learn")){learnStarted();await gate;data={lessons:[lesson]};}
  else if(path.endsWith("/attempts"))data={attempts:[]};
  else if(path.endsWith("/appeals"))data={appeals:[]};
  else throw Error("unmocked academy path: "+path);
  await route.fulfill({status:200,json:data});
 });
 await page.goto("/academy?tab=learning");
 await page.getByRole("button",{name:"Продолжить",exact:true}).click();
 await started;
 await page.getByRole("button",{name:"Каталог",exact:true}).click();
 const response=page.waitForResponse(r=>new URL(r.url()).pathname.endsWith("/learn"));
 releaseLearn();await response;
 await expect(page.getByRole("heading",{name:"Каталог",exact:true})).toBeVisible();
 await expect(page.getByRole("button",{name:"Каталог",exact:true})).toHaveAttribute("aria-current","page");
 await page.getByRole("button",{name:"Моё обучение",exact:true}).click();
 await expect(page.getByText(lesson.body,{exact:true})).toHaveCount(0);
});

for(const [status,code] of [[401,"CLIENT_SESSION_REQUIRED"],[402,"ACADEMY_ENTITLEMENT_REQUIRED"]] as const) test(`an authority denial ${status} from ancillary learning history never exposes the returned lesson`,async({page})=>{
 await page.route("**/v1/academy/**",async route=>{
  const path=new URL(route.request().url()).pathname;
  let data:unknown={};
  if(path==="/v1/academy/courses"||path==="/v1/academy/my-courses")data={courses:[]};
  else if(path==="/v1/academy/my-enrollments")data={enrollments:[enrollment]};
  else if(path==="/v1/academy/review/attempts")data={attempts:[]};
  else if(path==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  else if(path==="/v1/academy/author/cohorts"||path.endsWith("/cohorts"))data={cohorts:[]};
  else if(path==="/v1/academy/me/course-access")data={course_ids:[draft.id]};
  else if(path==="/v1/academy/me/certificates")data={certificates:[]};
  else if(path==="/v1/academy/bank/orders"){expect(route.request().method()).toBe("GET");data={identity_id:"88888888-8888-4888-8888-888888888888",orders:[]};}
  else if(path.endsWith("/learn"))data={lessons:[lesson]};
  else if(path.endsWith("/attempts"))return route.fulfill({status,json:{code}});
  else if(path.endsWith("/appeals"))data={appeals:[]};
  else throw Error("unmocked academy path: "+path);
  await route.fulfill({status:200,json:data});
 });
 await page.goto("/academy?tab=learning");
 await page.getByRole("button",{name:"Продолжить",exact:true}).click();
 await expect(page.getByRole("status").filter({hasText:code})).toBeVisible({timeout:4000});
 await expect(page.getByText(lesson.body,{exact:true})).toHaveCount(0);
 await expect(page.getByRole("heading",{name:"Прохождение курса"})).toHaveCount(0);
 if(status===401)await expect(page.getByRole("button",{name:"Продолжить",exact:true})).toHaveCount(0);
});

for(const change of ["REVOKED","WRONG_VERSION","SESSION_EXPIRED","TIMEOUT"] as const) test(`visible private lesson closes automatically after ${change} without a learner action`,async({page})=>{
 let changed=false,checks=0;
 await page.route("**/v1/academy/**",async route=>{
  const path=new URL(route.request().url()).pathname;
  let data:unknown={};
  if(path==="/v1/academy/courses"||path==="/v1/academy/my-courses")data={courses:[]};
  else if(path==="/v1/academy/my-enrollments"){
   checks++;
   if(changed&&change==="SESSION_EXPIRED")return route.fulfill({status:401,json:{code:"CLIENT_SESSION_REQUIRED"}});
   if(changed&&change==="TIMEOUT")return; // Browser request stays pending past the bounded authority deadline.
   data={enrollments:[{...enrollment,access_state:changed&&change==="REVOKED"?"REVOKED":"ACTIVE",version_id:changed&&change==="WRONG_VERSION"?lesson.id:enrollment.version_id}]};
  }
  else if(path==="/v1/academy/review/attempts")data={attempts:[]};
  else if(path==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  else if(path==="/v1/academy/author/cohorts"||path.endsWith("/cohorts"))data={cohorts:[]};
  else if(path==="/v1/academy/me/course-access")data={course_ids:[draft.id]};
  else if(path==="/v1/academy/me/certificates")data={certificates:[]};
  else if(path==="/v1/academy/bank/orders"){expect(route.request().method()).toBe("GET");data={identity_id:"88888888-8888-4888-8888-888888888888",orders:[]};}
  else if(path.endsWith("/learn"))data={lessons:[lesson]};
  else if(path.endsWith("/attempts"))data={attempts:[]};
  else if(path.endsWith("/appeals"))data={appeals:[]};
  else throw Error("unmocked academy path: "+path);
  return route.fulfill({status:200,json:data});
 });
 await page.goto("/academy?tab=learning");
 await page.getByRole("button",{name:"Продолжить",exact:true}).click();
 await expect(page.getByText(lesson.body,{exact:true})).toBeVisible();
 await expect.poll(()=>checks).toBeGreaterThanOrEqual(3);
 changed=true;
 await expect(page.getByRole("heading",{name:"Прохождение курса"})).toHaveCount(0,{timeout:6000});
 await expect(page.getByText(lesson.body,{exact:true})).toHaveCount(0);
 if(change==="SESSION_EXPIRED")await expect(page.getByRole("button",{name:"Продолжить",exact:true})).toHaveCount(0);
});

for(const change of ["401","403","VERSION","BODY","TIMEOUT"] as const) test(`author reading preview closes when authority changes: ${change}`,async({page})=>{
 let changed=false,reads=0,mutations=0,release!:()=>void;
 const gate=new Promise<void>(resolve=>{release=resolve});
 const outline={state:"DRAFT",version_id:draft.version_id,modules:[{id:lesson.module_id,version_id:draft.version_id,title:"Модуль",ordinal:1}],lessons:[lesson]};
 await page.route("**/v1/academy/**",async route=>{
  const request=route.request(),path=new URL(request.url()).pathname;
  if(request.method()!=="GET")mutations++;
  let data:unknown={};
  if(path==="/v1/academy/my-courses")data={courses:changed&&(change==="401"||change==="403")?[]:[draft]};
  else if(path==="/v1/academy/courses")data={courses:[]};
  else if(path==="/v1/academy/my-enrollments")data={enrollments:[]};
  else if(path==="/v1/academy/review/attempts")data={attempts:[]};
  else if(path==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  else if(path==="/v1/academy/author/cohorts")data={cohorts:[]};
  else if(path==="/v1/academy/me/course-access")data={course_ids:[]};
  else if(path==="/v1/academy/me/certificates")data={certificates:[]};
  else if(path==="/v1/academy/bank/orders"){expect(route.request().method()).toBe("GET");data={identity_id:"88888888-8888-4888-8888-888888888888",orders:[]};}
  else if(path.endsWith("/rights/original"))data={confirmed:false,provenance_ref:""};
  else if(path.endsWith("/outline")){
   reads++;
   if(changed&&(change==="401"||change==="403"))return route.fulfill({status:Number(change),json:{code:"DENIED"}});
   if(changed&&change==="TIMEOUT")await gate;
   data=changed&&change==="VERSION"?{...outline,version_id:lesson.id}:changed&&change==="BODY"?{...outline,lessons:[{...lesson,body:"Новая версия текста"}]}:outline;
  }else throw Error("unmocked academy path: "+path);
  return route.fulfill({status:200,json:data}).catch(()=>{});
 });
 try{
  await page.goto("/academy?tab=courses&course_id="+draft.id+"&version_id="+draft.version_id);
  await page.getByRole("button",{name:"Предпросмотр",exact:true}).click();
  await expect(page.getByText(lesson.body,{exact:true})).toBeVisible();
  await expect.poll(()=>reads).toBeGreaterThanOrEqual(3);
  changed=true;
  await expect(page.getByText(lesson.body,{exact:true})).toHaveCount(0,{timeout:6000});
  await expect(page.getByRole("region",{name:"Предпросмотр курса"})).toHaveCount(0);
  await expect(page.getByText("Предпросмотр закрыт. Откройте курс повторно.")).toBeVisible();
  expect(mutations).toBe(0);
 }finally{release();}
});
