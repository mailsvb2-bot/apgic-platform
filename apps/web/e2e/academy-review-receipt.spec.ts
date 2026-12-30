import {expect,test} from "@playwright/test";
const id="11111111-1111-4111-8111-111111111111";
const owner="44444444-4444-4444-8444-444444444444";
const enrollment="22222222-2222-4222-8222-222222222222";
const lesson="33333333-3333-4333-8333-333333333333";
const work={attempt_id:id,enrollment_id:enrollment,lesson_id:lesson,attempt_no:1,
 response_text:"Приватная письменная работа",submitted_at:"2026-01-01T00:00:00Z",rubric_version:"v1",passing_score:70,
 course_title:"Курс",lesson_title:"Задание"};
test("teacher recovers lost grade through read-only exact history and cannot edit the recovery",async({page})=>{
 const requests:unknown[]=[];let evaluated=false,receiptReads=0;
 await page.route("**/v1/academy/**",async route=>{
  const req=route.request(),path=new URL(req.url()).pathname;let body:unknown={};let status=200;
  if(req.method()==="POST"&&path==="/v1/academy/attempts/"+id+"/evaluate/confirmed-owner"){
   expect(req.headers()["x-academy-identity"]).toBe(owner);requests.push(req.postDataJSON());evaluated=true;await route.abort("connectionreset");return;
  }else if(path==="/v1/academy/review/history"&&new URL(req.url()).searchParams.get("selected")===id){
   expect(req.method()).toBe("GET");expect(req.headers()["x-academy-identity"]).toBe(owner);receiptReads++;
   if(receiptReads===1)status=503;else body={identity_id:owner,kind:"GRADE",items:[{id,attempt_id:id,course_title:work.course_title,lesson_title:work.lesson_title,attempt_no:1,rubric_version:"v1",original_result:"PASSED",original_score:90,decision:"PASSED",decided_at:"2026-01-01T01:00:00Z",evidence_ref:"review/exact"}]};
  }else if(path==="/v1/academy/review/attempts")body={identity_id:owner,attempts:evaluated?[]:[work]};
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
 await expect(page.getByText(work.response_text)).toBeVisible();
 await expect(page.getByRole("button",{name:"Зафиксировать оценку"})).toBeDisabled();
 await page.getByRole("button",{name:"Проверить эту работу"}).click();
 await page.locator("#academy-score").fill("90");
 await page.locator("#academy-evidence").fill("review/exact");
 await page.getByRole("button",{name:"Зафиксировать оценку"}).click();
 await expect(page.getByText("Ответ не подтверждён.",{exact:false})).toBeVisible();
 await expect(page.getByText(work.response_text)).toHaveCount(0);
 await expect(page.locator("#academy-score")).toBeDisabled();
 await expect(page.locator("#academy-evidence")).toBeDisabled();
 await page.getByRole("button",{name:"Проверить то же решение"}).click();
 await expect(page.getByText("Оценка подтверждена сервером.")).toBeVisible();
 expect(requests).toEqual([{score:90,evidence_ref:"review/exact"}]);expect(receiptReads).toBe(2);
 await expect(page.getByRole("button",{name:"Зафиксировать оценку"})).toBeDisabled();
});
