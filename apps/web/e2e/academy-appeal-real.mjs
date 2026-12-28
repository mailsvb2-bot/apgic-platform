import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {academyAppealDecision} from "../../../packages/contracts/src/academy-access.ts";
import {confirmedAcademyAppealPath,readConfirmedAcademyAppealQueue,readConfirmedAcademyAppealReceipt} from "../../../packages/contracts/src/academy-appeal-confirmed.ts";
const api=process.env.APGIC_APPEAL_TEST_ORIGIN,fixture=JSON.parse(process.env.APGIC_APPEAL_TEST_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const strictPath=confirmedAcademyAppealPath(fixture.id),legacyPath="/v1/academy/review/appeals/"+fixture.id;
const native=actor=>async(path,body,owner)=>{
 const response=await fetch(api+path,{method:body===undefined?"GET":"POST",redirect:"error",cache:"no-store",headers:{Cookie:actor,"Accept":"application/json","Content-Type":"application/json",...(owner?{"X-Academy-Identity":owner}:{})},body:body===undefined?undefined:JSON.stringify(body)});
 if(!response.ok)throw Object.assign(Error("signed native HTTP rejected"),{status:response.status});
 return response.json();
};
const ownerRequest=native(fixture.owner),foreignRequest=native(fixture.other);
const before=await readConfirmedAcademyAppealQueue(ownerRequest,fixture.ownerID),work=before.appeals.find(x=>x.id===fixture.id);
assert.ok(work);assert.equal(work.attempt_id,fixture.attemptID);assert.equal(work.state,"SUBMITTED");assert.ok(!work.reason&&!work.response_text);
const claim={owner:fixture.ownerID,decision:academyAppealDecision(work,"UNDER_REVIEW","")};
await assert.rejects(readConfirmedAcademyAppealReceipt(ownerRequest,claim),e=>e.status===404);
const port=43381,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43382";
const temp=mkdtempSync(join(tmpdir(),"apg-appeal-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
let posts=0,appPosts=0,legacy=0,dropped=0,failedRead=0,terminal=false;
// Faults are injected only in the local browser transport, after the actual
// terminal POST reached and returned from the existing PostgreSQL owner.
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{
 const path=new URL(req.url,base).pathname;
 if(path===legacyPath)legacy++;
 if(path===strictPath&&req.method==="POST")posts++;
 if(path===strictPath&&req.method==="GET"&&terminal&&failedRead===0){failedRead++;res.writeHead(503,{"Content-Type":"application/json"});res.end("{}");return;}
 const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{
  if(path===strictPath&&req.method==="POST"&&posts===2&&out.statusCode===200){
   out.resume();out.on("end",()=>{
    terminal=true;dropped++;
    // Deliver headers and a deliberately incomplete body. A connection
    // reset before any response headers may cause Chromium transport to
    // replay the POST independently of application code. Here the response
    // has started, but JSON acknowledgement is lost, so test GET-only recovery.
    res.writeHead(200,{"Content-Type":"application/json","Content-Length":"128"});
    res.write("{",()=>setTimeout(()=>res.destroy(),40));
   });return;
  }
  res.writeHead(out.statusCode??502,out.headers);out.pipe(res);
 });
 u.on("error",()=>{if(!res.destroyed){res.writeHead(502);res.end();}});req.pipe(u);
});
await new Promise(r=>proxy.listen(43382,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250));}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
  const open=async viewport=>{
   const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);};
   await setCookie(fixture.owner);const page=await context.newPage();
   page.on("request",r=>{if(new URL(r.url()).pathname===strictPath&&r.method()==="POST")appPosts++;});
   await page.goto(tlsBase+"/academy?tab=reviews");
   const panel=page.getByRole("region",{name:"Независимый пересмотр"});
   await panel.getByRole("button",{name:"Открыть независимый пересмотр"}).click();
   const card=panel.locator("article").filter({has:page.getByRole("heading",{name:work.course_title+" — "+work.lesson_title,exact:true})});
   return {context,setCookie,page,panel,card};
  };
  const desktop=await open({width:1440,height:900});
  try{
   await desktop.card.getByRole("button",{name:"Принять апелляцию"}).waitFor();
   assert.equal(await desktop.panel.getByText(fixture.reason,{exact:false}).count(),0);
   await desktop.card.getByRole("button",{name:"Принять апелляцию"}).click();
   await desktop.panel.getByText("Апелляция принята на независимый пересмотр.").waitFor();
   await desktop.card.getByText(fixture.reason,{exact:false}).waitFor();
   await readConfirmedAcademyAppealReceipt(ownerRequest,claim);
   await assert.rejects(readConfirmedAcademyAppealReceipt(foreignRequest,{...claim,owner:fixture.otherID}),e=>e.status===404);
   console.log("REAL_SIGNED_WEB_APPEAL_CLAIM_OK",1440);
  }finally{await desktop.context.close();}
  const claimed=(await readConfirmedAcademyAppealQueue(ownerRequest,fixture.ownerID)).appeals.find(x=>x.id===fixture.id);
  assert.ok(claimed);assert.equal(claimed.state,"UNDER_REVIEW");assert.equal(claimed.reason,fixture.reason);
  assert.ok(!(await readConfirmedAcademyAppealQueue(foreignRequest,fixture.otherID)).appeals.some(x=>x.id===fixture.id));
  const resolution={owner:fixture.ownerID,decision:academyAppealDecision(claimed,"REJECTED",fixture.evidence)};
  const mobile=await open({width:390,height:844});
  try{
   await mobile.card.getByText(fixture.reason,{exact:false}).waitFor();
   await mobile.card.getByRole("button",{name:"Рассмотреть эту апелляцию"}).click();
   await mobile.card.getByLabel("Основание независимого решения").fill(fixture.evidence);
   await mobile.card.getByRole("button",{name:"Отклонить апелляцию"}).click();
   await mobile.panel.getByText("Ответ не подтверждён.",{exact:false}).waitFor();
   assert.equal(await mobile.panel.getByText(fixture.reason,{exact:false}).count(),0);
   await mobile.panel.getByRole("button",{name:"Проверить то же решение по апелляции"}).click();
   await mobile.panel.getByText("Решение по апелляции подтверждено.",{exact:false}).waitFor();
   assert.equal(appPosts,2);assert.equal(posts,2);assert.equal(dropped,1);assert.equal(failedRead,1);assert.equal(legacy,0);
   await readConfirmedAcademyAppealReceipt(ownerRequest,resolution);
   assert.ok(!(await readConfirmedAcademyAppealQueue(ownerRequest,fixture.ownerID)).appeals.some(x=>x.id===fixture.id));
   await assert.rejects(readConfirmedAcademyAppealReceipt(foreignRequest,{...resolution,owner:fixture.otherID}),e=>e.status===404);
   await mobile.setCookie(fixture.other);await mobile.page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await mobile.panel.getByRole("button",{name:"Открыть независимый пересмотр"}).waitFor();
   await mobile.panel.getByRole("button",{name:"Открыть независимый пересмотр"}).click();
   assert.equal(await mobile.panel.getByText(fixture.reason,{exact:false}).count(),0);
   assert.equal(posts,2);assert.equal(legacy,0);
   console.log("REAL_SIGNED_WEB_APPEAL_RESOLUTION_LOST_ACK_OK",390);
   console.log("REAL_SIGNED_NATIVE_APPEAL_RECEIPT_OK",JSON.stringify({appPosts,posts,dropped,failedRead,legacy}));
  }finally{await mobile.context.close();}
 }finally{await browser.close();}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true});}
