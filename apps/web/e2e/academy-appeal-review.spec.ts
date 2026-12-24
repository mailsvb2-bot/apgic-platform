import {expect,test} from "@playwright/test";
const id="11111111-1111-4111-8111-111111111111",attempt="22222222-2222-4222-8222-222222222222";
const work={id,attempt_id:attempt,state:"SUBMITTED",course_title:"Курс",lesson_title:"Задание",
 original_result:"PASSED",original_score:90,rubric_version:"v1",submitted_at:"2026-01-01T00:00:00Z"};
test("an independent reviewer claims, reads the original evidence, and recovers an unchanged decision after lost reply",async({page})=>{
 let state="SUBMITTED",revoked=false;const requests:unknown[]=[];
 await page.route("**/v1/academy/**",async route=>{
  const req=route.request(),path=new URL(req.url()).pathname;let body:unknown={};let status=200;
  if(req.method()==="POST"&&path==="/v1/academy/review/appeals/"+id){
   const decision=req.postDataJSON();requests.push(decision);state=decision.decision;
   if(requests.length===2){await route.abort("connectionreset");return;}
   body={id,attempt_id:attempt,state,evidence_ref:decision.evidence_ref,...(state==="UPHELD"?{resolved_at:"2026-01-01T01:00:00Z"}:{})};
  }else if(path==="/v1/academy/review/appeals"){
   if(revoked){status=403;}
   else body={appeals:state==="SUBMITTED"?[work]:state==="UNDER_REVIEW"?[{...work,state,reason:"Независимая проверка ответа",response_text:"Приватная работа ученика",original_evidence_ref:"review/original"}]:[]};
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
 expect(requests).toEqual([{decision:"UNDER_REVIEW",evidence_ref:""},{decision:"UPHELD",evidence_ref:"review/independent"},{decision:"UPHELD",evidence_ref:"review/independent"}]);
 state="UNDER_REVIEW";
 await expect(page.getByText("Приватная работа ученика")).toBeVisible();
 revoked=true;
 await expect(page.getByText("Очередь апелляций не подтверждена.",{exact:false})).toBeVisible();
 await expect(page.getByText("Приватная работа ученика")).toHaveCount(0);
});
