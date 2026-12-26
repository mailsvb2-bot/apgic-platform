// Actual signed API + isolated PostgreSQL + production Next. Local synthetic
// records only; native browser handoff is an injected sink, not a physical phone.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {openNativeAcademyHistoryExport} from "../../mobile/src/native-academy-history-export.ts";
import {requireAcademyLearningHistory,academyLearningHistoryPage} from "../../../packages/contracts/src/academy-learning-history.ts";
const api=process.env.APGIC_ACADEMY_HISTORY_ORIGIN,fixture=JSON.parse(process.env.APGIC_ACADEMY_HISTORY_FIXTURE||"{}");assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
let opened="";
assert.equal(await openNativeAcademyHistoryExport({baseURL:api,sessionCookie:fixture.owner},()=>true,async value=>{opened=value}),true);assert.equal(opened,"https://apgic.ru"+academyLearningHistoryPage);
let reads=0,opens=0;await assert.rejects(openNativeAcademyHistoryExport({baseURL:api,sessionCookie:fixture.owner},()=>true,async()=>{opens++},async(url,init)=>{
 reads++;const headers=new Headers(init?.headers);if(reads===2)headers.set("Cookie",fixture.foreign);return fetch(url,{...init,headers});
}));assert.equal(opens,0);assert.equal(reads,2);
console.log("REAL_NATIVE_SIGNED_ACADEMY_HISTORY_HANDOFF_AND_SWITCH_OK");
const port=43415,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43416";
const temp=mkdtempSync(join(tmpdir(),"apg-academy-history-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},r=>{res.writeHead(r.statusCode??502,r.headers);r.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});await new Promise(r=>proxy.listen(43416,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+academyLearningHistoryPage)).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);const page=await context.newPage();
   if(viewport.width===1440){await page.goto(tlsBase+"/academy");await page.getByRole("button",{name:"Моё обучение",exact:true}).click();}else await page.goto(tlsBase+academyLearningHistoryPage);
   const button=page.getByRole("button",{name:"Скачать историю обучения (JSON)"});await button.waitFor();
   const receive=async(id,count,attempts)=>{const pending=page.waitForEvent("download");await button.click();const file=await pending;assert.equal(file.suggestedFilename(),"apgic-academy-history.json");const text=readFileSync(await file.path(),"utf8"),data=JSON.parse(text);requireAcademyLearningHistory(data,id);assert.equal(data.enrollments.length,count);assert.equal(data.enrollments.flatMap(r=>r.attempts).length,attempts);assert.ok(!text.includes("SENSITIVE_SYNTHETIC_ANSWER")&&!text.includes("private/synthetic")&&!text.includes("entitlement_id"));return data;};
   const own=await receive(fixture.ownerID,101,205);const revoked=own.enrollments.find(r=>r.enrollment.id===fixture.enrollment);assert.equal(revoked.enrollment.state,"REVOKED");assert.equal(revoked.enrollment.access_state,"REVOKED");assert.equal(revoked.attempts.length,205);assert.ok(revoked.attempts.some(a=>a.result==="PASSED"));assert.ok(revoked.attempts.some(a=>a.result==="FAILED"));
   // Switch actual cookies while signed export response is in-flight. The old
   // account file must not be constructed by the client, even before download.
   await page.goto(tlsBase+academyLearningHistoryPage);let staleFiles=0;const listener=()=>staleFiles++;page.on("download",listener);
   let resolveSwitch;const switched=new Promise(resolve=>{resolveSwitch=resolve});
   await page.route("**/v1/academy/me/history/export",async route=>{assert.equal(route.request().headers()["x-academy-history-identity"],fixture.ownerID);const reply=await route.fetch();assert.equal(reply.status(),200);await context.clearCookies();await setCookie(fixture.foreign);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await route.fulfill({response:reply}).catch(()=>{});resolveSwitch();});
   await button.click();await switched;await page.waitForFunction(()=>!document.querySelector("main section button")?.disabled);await page.unroute("**/v1/academy/me/history/export");assert.equal(staleFiles,0);page.off("download",listener);
   await receive(fixture.foreignID,1,0);
   // The oversized owner gets an explicit error and zero file.
   await context.clearCookies();await setCookie(fixture.oversized);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));let oversizedFiles=0;page.on("download",()=>oversizedFiles++);await button.click();await page.getByText("История превышает предел полного экспорта. Неполный файл не создан.",{exact:true}).waitFor();assert.equal(oversizedFiles,0);
   console.log("REAL_SIGNED_WEB_COMPLETE_ACADEMY_HISTORY_OK",viewport.width);
  }finally{await context.close()}
 }
 }finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
