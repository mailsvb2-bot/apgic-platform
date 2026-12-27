import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readAssessment} from "../../../packages/contracts/src/academy-assessment-readback.ts";
const api=process.env.APGIC_ACADEMY_RESUME_ORIGIN, f=JSON.parse(process.env.APGIC_ACADEMY_RESUME_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const attemptPath=`/v1/academy/enrollments/${f.enrollment}/assessments/${f.lesson}/attempts`;
const signedRead=cookie=>async(path,body,owner)=>{const response=await fetch(api+path,{method:body===undefined?"GET":"POST",headers:{Cookie:cookie,"Content-Type":"application/json","X-Academy-Identity":owner},body:body===undefined?undefined:JSON.stringify(body)});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const native=()=>readAssessment(signedRead(f.owner),f.buyer,f.enrollment,f.lesson);
const grade=async(id,score)=>{const result=await fetch(api+`/v1/academy/attempts/${id}/evaluate`,{method:"POST",headers:{Cookie:f.author,"Content-Type":"application/json"},body:JSON.stringify({score,evidence_ref:"academy/synthetic-review/browser"})});assert.equal(result.status,200);return await result.json()};
assert.equal((await native()).attempts.length,0);
const port=43390,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43391";
const temp=mkdtempSync(join(tmpdir(),"apg-assessment-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43391,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/academy")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(f.owner);
   const p=await context.newPage();await p.goto(tlsBase+"/academy?tab=learning");
   const row=p.getByText(f.courseTitle+" · версия",{exact:false});await row.waitFor();await row.locator("..").getByRole("button",{name:"Продолжить",exact:true}).click();
   await p.getByRole("button",{name:"Проверить историю задания"}).click();
   if(width===390){
    let dropped=false;
    await p.route("**"+attemptPath,async route=>{if(route.request().method()!=="POST"||dropped){await route.continue();return}dropped=true;const response=await route.fetch();assert.equal(response.status(),201);const receipt=await response.json();assert.equal((await grade(receipt.id,40)).result,"FAILED");await route.abort("failed")});
    await p.getByLabel("Ответ",{exact:true}).fill("Synthetic browser original answer");
    await p.getByRole("button",{name:"Отправить на проверку",exact:true}).click();
    await p.getByRole("button",{name:"Повторить подтверждение той же попытки"}).click();
    await p.getByText("Попытка 1: Не зачтено",{exact:false}).waitFor();assert.equal((await native()).attempts.length,1);
    let appealDropped=false;await p.route("**/v1/academy/attempts/*/appeals",async route=>{if(appealDropped){await route.continue();return}appealDropped=true;const result=await route.fetch();assert.equal(result.status(),201);await route.abort("failed")});
    await p.getByLabel("Причина апелляции").fill("Synthetic browser independent review");
    await p.getByRole("button",{name:"Оспорить оценку"}).click();await p.getByText("Апелляция:",{exact:false}).waitFor();assert.equal((await native()).appeals.length,1);
   }else{
    await p.getByText("Попытка 1: Не зачтено",{exact:false}).waitFor();await p.getByText("Апелляция:",{exact:false}).waitFor();
    await p.getByLabel("Ответ",{exact:true}).fill("Synthetic browser deliberate second");
    await p.getByRole("button",{name:"Отправить на проверку",exact:true}).click();
    await p.getByText("Попытка 2: Ожидает проверки",{exact:false}).waitFor();const before=await native();assert.equal(before.attempts.length,2);
    assert.equal((await grade(before.attempts[1].id,90)).result,"PASSED");
    await p.getByRole("button",{name:"Проверить историю задания"}).click();await p.getByText("Попытка 2: Зачтено",{exact:false}).waitFor();
    await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await p.getByText("Попытка 2: Зачтено",{exact:false}).waitFor({state:"detached"});
   }
   console.log("REAL_WEB_ACADEMY_ASSESSMENT_RECOVERY_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
 const done=await native();assert.equal(done.attempts.length,2);assert.equal(done.attempts[0].result,"FAILED");assert.equal(done.attempts[1].result,"PASSED");assert.equal(done.appeals.length,1);
 await assert.rejects(readAssessment(signedRead(f.foreign),f.foreignID,f.enrollment,f.lesson),e=>e.status===404);
 console.log("REAL_NATIVE_ACADEMY_ASSESSMENT_RECOVERY_OK");
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
