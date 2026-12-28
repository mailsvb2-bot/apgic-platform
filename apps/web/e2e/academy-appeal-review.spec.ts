import {expect,test} from "@playwright/test";
const id="11111111-1111-4111-8111-111111111111",attempt="22222222-2222-4222-8222-222222222222",owner="33333333-3333-4333-8333-333333333333";
const work={id,attempt_id:attempt,state:"SUBMITTED",course_title:"Курс",lesson_title:"Задание",
 original_result:"PASSED",original_score:90,rubric_version:"v1",submitted_at:"2026-01-01T00:00:00Z"};
test("an independent reviewer claims, reads the original evidence, and recovers an unchanged decision after lost reply",async({page})=>{
 let state="SUBMITTED",revoked=false,evidence="",terminalReads=0;const requests:unknown[]=[];
 await page.route("**/v1/academy/**",async route=>{
  const req=route.request(),path=new URL(req.url()).pathname;let body:unknown={};let status=200;
  if(path==="/v1/academy/review/appeals/"+id+"/confirmed-owner"){
   expect(req.headers()["x-academy-identity"]).toBe(owner);
   if(req.method()==="POST"){
    const decision=req.postDataJSON();requests.push(decision);state=decision.decision;evidence=decision.evidence_ref;
    expect(decision.attempt_id).toBe(attempt);
    if(requests.length===2){await route.abort("connectionreset");return;}
   }else if(state==="UPHELD"&&++terminalReads===1){status=503;}
   body={identity_id:owner,receipt:{id,attempt_id:attempt,state,evidence_ref:evidence,...(state==="UPHELD"?{resolved_at:"2026-01-01T01:00:00Z"}:{})}};
  }else if(path==="/v1/academy/review/appeals/confirmed-owner"){
   if(revoked){status=403;}
   else body={identity_id:owner,appeals:state==="SUBMITTED"?[work]:state==="UNDER_REVIEW"?[{...work,state,reason:"Независимая проверка ответа",response_text:"Приватная работа ученика",original_evidence_ref:"review/original"}]:[]};
  }else if(path==="/v1/academy/review/attempts")body={attempts:[]};
  else if(path.endsWith("courses"))body={courses:[]};
  else if(path.endsWith("my-enrollments"))body={enrollments:[]};
  else if(path.endsWith("course-access"))body={course_ids:[]};
  else if(path.endsWith("certificates"))body={certificates:[]};
  else if(path.endsWith("author/report"))body={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  else if(path.endsWith("cohorts"))body={cohorts:[]};
  else status=404;
  await route.fulfill({status,contentType:"application/json",body:JSON.stringify(body)});
 });
 await page.goto("/academy?tab=reviews");
 await page.getByRole("button",{name:"Открыть независимый пересмотр"}).click();
 await expect(page.getByText("Приватная работа ученика")).toHaveCount(0);
 await expect(page.getByRole("button",{name:"Принять апелляцию"})).toBeVisible();
 await page.getByRole("button",{name:"Принять апелляцию"}).click();
 await expect(page.getByText("Приватная работа ученика")).toBeVisible();
 await page.getByRole("button",{name:"Рассмотреть эту апелляцию"}).click();
 await page.getByLabel("Основание независимого решения").fill("review/independent");
 await page.getByRole("button",{name:"Удовлетворить апелляцию"}).click();
 await expect(page.getByText("Ответ не подтверждён.",{exact:false})).toBeVisible();
 await expect(page.getByText("Приватная работа ученика")).toHaveCount(0);
 await expect(page.getByLabel("Основание независимого решения")).toHaveCount(0);
 await page.getByRole("button",{name:"Проверить то же решение по апелляции"}).click();
 await expect(page.getByText("Решение по апелляции подтверждено.",{exact:false})).toBeVisible();
 expect(requests).toEqual([{attempt_id:attempt,decision:"UNDER_REVIEW",evidence_ref:""},{attempt_id:attempt,decision:"UPHELD",evidence_ref:"review/independent"}]);expect(terminalReads).toBe(2);
 state="UNDER_REVIEW";
 await expect(page.getByText("Приватная работа ученика")).toBeVisible();
 revoked=true;
 await expect(page.getByText("Очередь апелляций не подтверждена.",{exact:false})).toBeVisible();
 await expect(page.getByText("Приватная работа ученика")).toHaveCount(0);
});

test("stale independent reviewer card cannot claim under a different signed account",async({page})=>{
 let switched=false,posted=0,readbacks=0;
 const foreign="44444444-4444-4444-8444-444444444444";
 await page.route("**/v1/academy/**",route=>{
  const req=route.request(),path=new URL(req.url()).pathname;
  if(path==="/v1/academy/review/appeals/confirmed-owner"){
   return route.fulfill({json:{identity_id:owner,appeals:[work]}});
  }
  if(path==="/v1/academy/review/appeals/"+id+"/confirmed-owner"){
   if(req.method()==="GET"){readbacks++;return route.fulfill({status:404,json:{}});}
   posted++;expect(req.headers()["x-academy-identity"]).toBe(owner);expect(switched).toBe(true);
   return route.fulfill({status:403,json:{identity_id:foreign}});
  }
  if(path==="/v1/academy/review/attempts")return route.fulfill({json:{attempts:[]}});
  if(path.endsWith("courses"))return route.fulfill({json:{courses:[]}});
  if(path.endsWith("my-enrollments"))return route.fulfill({json:{enrollments:[]}});
  if(path.endsWith("course-access"))return route.fulfill({json:{course_ids:[]}});
  if(path.endsWith("certificates"))return route.fulfill({json:{certificates:[]}});
  return route.fulfill({status:404,json:{}});
 });
 await page.goto("/academy?tab=reviews");
 await page.getByRole("button",{name:"Открыть независимый пересмотр"}).click();
 await expect(page.getByRole("button",{name:"Принять апелляцию"})).toBeVisible();
 switched=true;await page.getByRole("button",{name:"Принять апелляцию"}).click();
 await expect(page.getByText("Решение отклонено сервером.",{exact:false})).toBeVisible();
 expect(posted).toBe(1);expect(readbacks).toBe(0);
 await expect(page.getByRole("button",{name:"Принять апелляцию"})).toHaveCount(0);
});

for(const status of [404,307] as const){
 test(`strict independent reviewer rejects old-node ${status} without legacy mutation`,async({page})=>{
  let posts=0,readbacks=0,legacy=0;
  const strictPath="/v1/academy/review/appeals/"+id+"/confirmed-owner",legacyPath="/v1/academy/review/appeals/"+id;
  await page.route("**/v1/academy/**",route=>{
   const req=route.request(),path=new URL(req.url()).pathname;
   if(path==="/v1/academy/review/appeals/confirmed-owner")return route.fulfill({json:{identity_id:owner,appeals:[work]}});
   if(path===strictPath){
    expect(req.headers()["x-academy-identity"]).toBe(owner);
    if(req.method()==="POST"){
     posts++;
     return status===307?route.fulfill({status,headers:{location:legacyPath}}):route.fulfill({status,json:{}});
    }
    readbacks++;return route.fulfill({status:404,json:{}});
   }
   if(path===legacyPath){legacy++;return route.fulfill({json:{id,attempt_id:attempt,state:"UNDER_REVIEW",evidence_ref:""}});}
   if(path==="/v1/academy/review/attempts")return route.fulfill({json:{attempts:[]}});
   if(path.endsWith("courses"))return route.fulfill({json:{courses:[]}});
   if(path.endsWith("my-enrollments"))return route.fulfill({json:{enrollments:[]}});
   if(path.endsWith("course-access"))return route.fulfill({json:{course_ids:[]}});
   if(path.endsWith("certificates"))return route.fulfill({json:{certificates:[]}});
   return route.fulfill({status:404,json:{}});
  });
  await page.goto("/academy?tab=reviews");
  await page.getByRole("button",{name:"Открыть независимый пересмотр"}).click();
  await page.getByRole("button",{name:"Принять апелляцию"}).click();
  await expect(page.getByText("Решение отклонено сервером.",{exact:false})).toBeVisible();
  expect(posts).toBe(1);expect(legacy).toBe(0);
  // Fetch redirect:error may report only an ambiguous transport rejection;
  // the single strict GET must never forward or perform another mutation.
  expect(readbacks).toBe(status===307?1:0);
  await expect(page.getByText("Апелляция принята на независимый пересмотр.")).toHaveCount(0);
 });
}

test("independent reviewer opens later appeal page and returns to a fresh first page",async({page})=>{
 const items=Array.from({length:100},(_,i)=>({...work,id:`11111111-1111-4111-8111-${String(i).padStart(12,"0")}`,lesson_title:`Задание ${i}`}));
 const after="SUBMITTED:"+items.at(-1)!.id;
 const later={...work,lesson_title:"Следующее задание"};let stale=false,continuations=0;
 await page.route("**/v1/academy/**",route=>{
  const req=route.request(),url=new URL(req.url()),path=url.pathname;
  if(path==="/v1/academy/review/appeals/confirmed-owner"){
   if(url.searchParams.has("after")){
    expect(url.searchParams.get("after")).toBe(after);expect(req.headers()["x-academy-identity"]).toBe(owner);continuations++;
    return stale?route.fulfill({status:409,json:{}}):route.fulfill({json:{identity_id:owner,appeals:[later]}});
   }
   return route.fulfill({json:{identity_id:owner,appeals:items,next_cursor:after}});
  }
  if(path==="/v1/academy/review/attempts")return route.fulfill({json:{attempts:[]}});
  if(path.endsWith("courses"))return route.fulfill({json:{courses:[]}});
  if(path.endsWith("my-enrollments"))return route.fulfill({json:{enrollments:[]}});
  if(path.endsWith("course-access"))return route.fulfill({json:{course_ids:[]}});
  if(path.endsWith("certificates"))return route.fulfill({json:{certificates:[]}});
  return route.fulfill({status:404,json:{}});
 });
 await page.goto("/academy?tab=reviews");await page.getByRole("button",{name:"Открыть независимый пересмотр"}).click();
 await expect(page.getByText("Курс — Задание 99",{exact:true})).toBeVisible();
 await page.getByRole("button",{name:"Следующая страница апелляций"}).click();
 await expect(page.getByText("Курс — Следующее задание",{exact:true})).toBeVisible();
 await expect(page.getByText("Курс — Задание 99",{exact:true})).toHaveCount(0);
 await page.getByRole("button",{name:"К началу очереди"}).click();
 await expect(page.getByText("Курс — Задание 99",{exact:true})).toBeVisible();
 stale=true;await page.getByRole("button",{name:"Следующая страница апелляций"}).click();
 await expect(page.getByText("Очередь изменилась.",{exact:false})).toBeVisible();
 await expect(page.getByText("Курс — Задание 99",{exact:true})).toHaveCount(0);
 expect(continuations).toBeGreaterThanOrEqual(2);
});
