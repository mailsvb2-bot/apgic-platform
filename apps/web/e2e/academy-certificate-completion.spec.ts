import {expect,test} from "@playwright/test";

const owner="88888888-8888-4888-8888-888888888888";
const enrollment={identity_id:owner,id:"44444444-4444-4444-8444-444444444444",version_id:"33333333-3333-4333-8333-333333333333",course_id:"11111111-1111-4111-8111-111111111111",course_title:"Учебный курс",version_no:2,state:"ACTIVE",access_state:"ACTIVE"};
const lesson={id:"55555555-5555-4555-8555-555555555555",module_id:"66666666-6666-4666-8666-666666666666",title:"Последний урок",kind:"READING",ordinal:1,body:"Прочитанный материал",available:true,completed:true};
const token="A".repeat(43);
const receipt={id:"77777777-7777-4777-8777-777777777777",enrollment_id:enrollment.id,version_id:enrollment.version_id,state:"ACTIVE",verification_url:"/v1/academy/certificates/verify/"+token,evidence_candidate_state:"PENDING_VERIFICATION",issued_at:"2026-12-24T09:00:00Z"};
const credential={...receipt,course_title:enrollment.course_title,course_version:2,learning_access_state:"ACTIVE"};
const completePath=`/v1/academy/enrollments/${enrollment.id}/complete/confirmed-owner`;
const readPath=`/v1/academy/enrollments/${enrollment.id}/certificate`;

for(const scenario of ["confirmed","lost","wrong-receipt","wrong-canonical","revoked","late-after-navigation","incomplete","old-node","old-node-redirect"] as const){
 test(`course completion requires exact durable credential: ${scenario}`,async({page})=>{
  let completed=false,posts=0,reads=0,legacyPosts=0,release!:()=>void,started!:()=>void;
  const gate=new Promise<void>(resolve=>{release=resolve;});
  const inFlight=new Promise<void>(resolve=>{started=resolve;});
  await page.route("**/v1/academy/**",async route=>{
   const url=new URL(route.request().url()),path=url.pathname;
   let data:unknown={};
   if(path==="/v1/academy/courses"||path==="/v1/academy/my-courses")data={courses:[]};
   else if(path==="/v1/academy/my-enrollments"){
    const revoked=completed&&scenario==="revoked";
    data={identity_id:owner,enrollments:[{...enrollment,state:completed?"COMPLETED":"ACTIVE",access_state:revoked?"REVOKED":"ACTIVE"}],
     ...(url.searchParams.has("selected")?{progress:revoked?{action:"ACCESS_REVOKED",total:0,completed:0}:scenario==="incomplete"?{action:"CONTINUE_LESSON",total:1,completed:0,next_lesson_id:lesson.id}:{action:completed?"CHECK_CERTIFICATE":"COMPLETE_COURSE",total:1,completed:1}}:{})};
   }
   else if(path==="/v1/academy/review/attempts"||path.endsWith("/attempts"))data={attempts:[]};
   else if(path.endsWith("/appeals")&&path!=="/v1/academy/review/appeals")data={appeals:[]};
   else if(path==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
   else if(path==="/v1/academy/author/cohorts"||path.endsWith("/cohorts"))data={cohorts:[]};
   else if(path==="/v1/academy/me/course-access")data={course_ids:[enrollment.course_id]};
   else if(path==="/v1/academy/me/certificates")data={identity_id:owner,certificates:[]};
   else if(path==="/v1/academy/bank/orders"){expect(route.request().method()).toBe("GET");data={identity_id:"88888888-8888-4888-8888-888888888888",orders:[]};}
   else if(path.endsWith("/learn"))data={lessons:[{...lesson,completed:scenario!=="incomplete"}]};
   else if(path===completePath){
    expect(route.request().headers()["x-academy-identity"]).toBe(owner);
    posts++;
    if(scenario==="old-node")return route.fulfill({status:404,json:{code:"NOT_FOUND"}});
    if(scenario==="old-node-redirect")return route.fulfill({status:307,headers:{location:completePath.replace("/confirmed-owner","")}});
    completed=true;
    if(scenario==="late-after-navigation"){started();await gate;}
    if(scenario==="lost")return route.abort("connectionreset");
    return route.fulfill({status:201,json:scenario==="wrong-receipt"?{...receipt,verification_url:"https://evil.example/credential"}:receipt});
   }else if(path===completePath.replace("/confirmed-owner","")){
    legacyPosts++;completed=true;return route.fulfill({status:201,json:receipt});
   }else if(path===readPath){
    reads++;
    expect(route.request().headers()["x-academy-identity"]).toBe(owner);
    data=scenario==="wrong-canonical"?{...credential,identity_id:owner,enrollment_id:"foreign"}:{...credential,identity_id:owner};
   }else throw Error("unmocked academy path: "+path);
   return route.fulfill({status:200,json:data});
  });
  await page.goto("/academy?tab=learning");
  await page.getByRole("button",{name:"Продолжить",exact:true}).click();
  await expect(page.getByRole("heading",{name:"Прохождение курса"})).toBeVisible();
  const finish=page.getByRole("button",{name:"Завершить курс и получить сертификат"});
  if(scenario==="incomplete"){
   await expect(page.getByText("Выполнено уроков: 0 из 1.")).toBeVisible();
   await expect(finish).toBeDisabled();expect(posts).toBe(0);return;
  }
  await expect(page.getByText("Выполнено уроков: 1 из 1.")).toBeVisible();
  await finish.click();
  const link=page.getByRole("button",{name:"Проверить сертификат обучения"});
  if(scenario==="late-after-navigation"){
   await inFlight;
   await page.getByRole("button",{name:"Каталог",exact:true}).click();
   release();
   await expect(page.getByRole("heading",{name:"Каталог",exact:true})).toBeVisible();
   await expect(link).toHaveCount(0);expect(reads).toBe(0);expect(posts).toBe(1);return;
  }
  if(scenario==="confirmed"||scenario==="lost"){
   await expect(link).toBeVisible();await expect(page.locator('a[href="/academy/certificates/'+token+'"]')).toHaveCount(0);
   await expect(page.getByRole("status").filter({hasText:scenario==="lost"?/^Сохранённое завершение найдено\. Сертификат подтверждён без повторного выпуска\.$/:/^Курс завершён, сертификат подтверждён в APGIC\.$/})).toBeVisible();
   await expect(page.getByRole("status").filter({hasText:/^Курс завершён; проверьте выданный сертификат\.\s*$/})).toBeVisible();
   expect(reads).toBeGreaterThanOrEqual(1);
   // Opening the completed course is read-only and restores the credential.
   await page.getByRole("button",{name:"Каталог",exact:true}).click();
   await page.getByRole("button",{name:"Моё обучение",exact:true}).click();
   await page.getByRole("button",{name:"Продолжить",exact:true}).click();
   await expect(link).toBeVisible();await expect(page.locator('a[href="/academy/certificates/'+token+'"]')).toHaveCount(0);
  }else if(scenario==="revoked"||scenario==="wrong-canonical"||scenario==="old-node"){
   await expect(page.getByRole("heading",{name:"Прохождение курса"})).toHaveCount(0);
   await expect(link).toHaveCount(0);
   if(scenario==="old-node")expect(reads).toBe(0);
  }else{
   await expect(page.getByRole("status").filter({hasText:"Завершение курса ещё не подтверждено"})).toBeVisible();
   await expect(link).toHaveCount(0);
   await expect(page.locator('a[href^="https://evil.example"]')).toHaveCount(0);
   if(scenario==="wrong-receipt"){
    await page.getByRole("button",{name:"Проверить сертификат",exact:true}).click();
    await expect(link).toBeVisible();await expect(page.locator('a[href="/academy/certificates/'+token+'"]')).toHaveCount(0);
   }
  }
  expect(posts).toBe(1);expect(legacyPosts).toBe(0);
 });
}

test("malformed public verification path never presents a certificate as valid",async({page})=>{
 await page.goto("/academy/certificates/not-a-token");
 await expect(page.getByRole("heading",{name:"Проверка сертификата обучения"})).toBeVisible();
 await expect(page.getByRole("alert").filter({hasText:"Сертификат не найден"})).toBeVisible();
 await expect(page.getByText("Сертификат действует")).toHaveCount(0);
});
