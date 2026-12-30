import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readEducationalOutcomes} from "../../../packages/contracts/src/academy-educational-outcomes.ts";
import {confirmAcademyGrade,requireAcademyReviewQueue,academyReviewQueuePagePath} from "../../../packages/contracts/src/academy-review-confirmation.ts";
import {academyReviewDecision} from "../../../packages/contracts/src/academy-access.ts";
import {readAssessment} from "../../../packages/contracts/src/academy-assessment-readback.ts";
const api=process.env.APGIC_ACADEMY_RESUME_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_RESUME_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(cookie,owner)=>async(path,body,expected=owner,signal)=>{const response=await fetch(api+path,{method:body===undefined?"GET":"POST",headers:{Cookie:cookie,"Content-Type":"application/json","X-Academy-Identity":expected},body:body===undefined?undefined:JSON.stringify(body),signal});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const history=(cookie,owner)=>(path,expected,signal)=>signed(cookie,owner)(path,undefined,expected,signal);
const nativeLearner=()=>readAssessment(signed(f.learner,f.learnerID),f.learnerID,f.enrollment,f.lesson);
const attemptPath=`/v1/academy/enrollments/${f.enrollment}/assessments/${f.lesson}/attempts`;
for(const [kind,cookie,owner,old,decision] of [["GRADE",f.author,f.authorID,f.oldestGrade,"FAILED"],["APPEAL",f.reviewer,f.reviewerID,f.oldestAppeal,"UPHELD"]]){
 const reader=history(cookie,owner),first=await readEducationalOutcomes(reader,kind,owner);assert.equal(first.items.length,10);
 const second=await readEducationalOutcomes(reader,kind,owner,first.next_cursor);assert.equal(second.items.length,2);assert.equal(second.items.at(-1).id,old);
 const exact=await readEducationalOutcomes(reader,kind,owner,"",old);assert.equal(exact.items[0].decision,decision);assert.equal(exact.items[0].original_score,40);
 assert.ok(exact.items[0].evidence_ref.endsWith("outcome-00"));
 await assert.rejects(readEducationalOutcomes(history(f.foreign,f.foreignID),kind,f.foreignID,"",old),e=>e.status===(kind==="GRADE"?404:403));
}
console.log("REAL_NATIVE_ACADEMY_EDUCATIONAL_OUTCOMES_OK");
const authorRequest=signed(f.author,f.authorID);
const gradeQueue=requireAcademyReviewQueue(await authorRequest("/v1/academy/review/attempts",undefined),f.authorID);
assert.equal(gradeQueue.attempts.length,100);assert.ok(gradeQueue.next_cursor);
const tail=requireAcademyReviewQueue(await authorRequest(academyReviewQueuePagePath(gradeQueue.next_cursor),undefined),f.authorID,gradeQueue.next_cursor);
assert.equal(tail.attempts.length,3);assert.equal(tail.next_cursor,undefined);
const gradeWork=tail.attempts.find(a=>a.attempt_id===f.nativeGrade);assert.ok(gradeWork);
let nativeWrites=0,nativeReceipts=0;
const recovered=await confirmAcademyGrade(async(path,body,owner,signal)=>{
 const result=await authorRequest(path,body,owner,signal);
 if(body!==undefined){nativeWrites++;throw Error("discarded committed grade ACK");}
 if(path.includes("/review/history?"))nativeReceipts++;
 return result;
},academyReviewDecision(gradeWork,90,"academy/grade/exact-lost-ack"),f.authorID,()=>true);
assert.equal(nativeWrites,1);assert.equal(nativeReceipts,1);assert.equal(recovered.id,f.nativeGrade);
console.log("REAL_NATIVE_AUTHOR_GRADE_LOST_ACK_OK");
const port=43390,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43391";
const temp=mkdtempSync(join(tmpdir(),"apg-outcomes-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43391,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/academy")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 async function session(width,cookie,work){
  const c=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{const setCookie=async value=>{const split=value.indexOf("=");await c.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(cookie);
   await work(await c.newPage(),setCookie);
  }finally{await c.close()}
 }
 try{for(const width of [390,1440]){
  for(const [title,cookie,old,decision] of [["История моих оценок",f.author,f.oldestGrade,"Не зачтено"],["История решений по апелляциям",f.reviewer,f.oldestAppeal,"Апелляция удовлетворена"]]){
   await session(width,cookie,async(p,setCookie)=>{
    await p.goto(tlsBase+"/academy?tab=reviews");const panel=p.getByRole("region",{name:title});
    await panel.getByRole("button",{name:"Открыть "+title.toLowerCase(),exact:true}).click();
    await panel.getByRole("button",{name:"Более ранние решения"}).click();
    await panel.getByRole("button",{name:"Проверить решение"}).last().click();
    await panel.getByText("Подтверждённое решение. ID: "+old,{exact:false}).waitFor();await panel.getByText(decision,{exact:false}).waitFor();
    assert.equal(await panel.getByText("Synthetic private", {exact:false}).count(),0);
    // Device/account switch cannot retain another reviewer's receipt.
    await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
    await panel.getByText("Подтверждённое решение. ID: "+old,{exact:false}).waitFor({state:"detached"});
   });
   console.log("REAL_WEB_ACADEMY_EDUCATIONAL_OUTCOME_OK",width,title);
  }
  await session(width,f.learner,async(p,setCookie)=>{
   await p.goto(tlsBase+"/academy?tab=learning");const row=p.getByText(f.courseTitle+" · версия",{exact:false});await row.waitFor();await row.locator("..").getByRole("button",{name:"Продолжить",exact:true}).click();
   await p.getByRole("button",{name:"Проверить историю задания"}).click();
   if(width===390){
    let raced=false;
    await p.route("**"+attemptPath,async route=>{
     if(route.request().method()!=="POST"||raced){await route.continue();return}raced=true;
     const other=await signed(f.learner,f.learnerID)(attemptPath,{response:"Synthetic other device response",expected_attempt_no:1});
     await signed(f.author,f.authorID)(`/v1/academy/attempts/${other.id}/evaluate`,{score:30,evidence_ref:"academy/synthetic-conflict"});
     await route.continue();
    });
    await p.getByLabel("Ответ",{exact:true}).fill("Synthetic browser changed response");
    await p.getByRole("button",{name:"Отправить на проверку",exact:true}).click();
    await p.getByRole("button",{name:"Проверить конфликт попытки"}).click();
    await p.getByText("Номер попытки уже занят.",{exact:false}).waitFor();
    assert.equal((await nativeLearner()).attempts.length,1);
    await p.getByText("Попытка 1: Не зачтено",{exact:false}).waitFor();assert.equal(await p.getByLabel("Ответ",{exact:true}).inputValue(),"");
   }else{
    await p.getByText("Попытка 1: Не зачтено",{exact:false}).waitFor();
    await p.getByLabel("Ответ",{exact:true}).fill("Synthetic deliberate second response");
    await p.getByRole("button",{name:"Отправить на проверку",exact:true}).click();
    await p.getByText("Попытка 2: Ожидает проверки",{exact:false}).waitFor();assert.equal((await nativeLearner()).attempts.length,2);
    await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await p.getByText("Попытка 2: Ожидает проверки",{exact:false}).waitFor({state:"detached"});
   }
  });
  console.log("REAL_WEB_ACADEMY_LEARNER_CONFLICT_OK",width);
  await session(width,f.author,async(p)=>{
   const target=width===390?f.web390:f.web1440,marker="Synthetic teacher grading "+width;
   await p.goto(tlsBase+"/academy?tab=reviews");
   await p.getByRole("button",{name:"Следующие работы"}).click();
   await p.getByRole("button",{name:"Предыдущие работы"}).waitFor();
   await p.getByRole("button",{name:"Предыдущие работы"}).click();
   await p.getByText("Synthetic queue filler 000",{exact:true}).waitFor();
   await p.getByRole("button",{name:"Следующие работы"}).click();
   const card=p.locator("#academy-reviews article").filter({hasText:marker});await card.getByRole("button",{name:"Проверить эту работу"}).click();
   await p.locator("#academy-score").fill("90");await p.locator("#academy-evidence").fill("academy/grade/exact-lost-ack");
   let writes=0,receipts=0;
   await p.route(url=>url.pathname.startsWith("/v1/academy/attempts/"+target+"/evaluate"),async route=>{
    const req=route.request();assert.equal(req.method(),"POST");assert.equal(new URL(req.url()).pathname,"/v1/academy/attempts/"+target+"/evaluate/confirmed-owner");assert.equal(req.headers()["x-academy-identity"],f.authorID);writes++;const committed=await route.fetch();assert.ok(committed.ok());await route.abort();
   });
   await p.route(url=>url.pathname==="/v1/academy/review/history",async route=>{const u=new URL(route.request().url());if(u.searchParams.get("selected")===target){receipts++;assert.equal(route.request().method(),"GET");assert.equal(route.request().headers()["x-academy-identity"],f.authorID);}await route.continue()});
   await p.getByRole("button",{name:"Зафиксировать оценку"}).click();
   await p.getByText("Оценка подтверждена сервером.",{exact:true}).waitFor();assert.equal(writes,1);assert.equal(receipts,1);await card.waitFor({state:"detached"});
   console.log("REAL_WEB_AUTHOR_GRADE_LOST_ACK_OK",width);
  });
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
