import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {confirmFreeEnrollment,freeEnrollmentIntent} from "../../../packages/contracts/src/academy-free-enrollment.ts";

const api=process.env.APGIC_ACADEMY_FREE_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_FREE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const pause=ms=>new Promise(r=>setTimeout(r,ms));
const bounded=async(task,ms,label)=>{let timer;try{return await Promise.race([task,new Promise((_,reject)=>{timer=setTimeout(()=>reject(Error(label+" deadline exceeded")),ms)})])}finally{clearTimeout(timer)}};
const port=19491,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:19492";
const temp=mkdtempSync(join(tmpdir(),"apg-free-enrollment-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.setTimeout(15000,()=>u.destroy(Error("upstream deadline")));u.on("error",()=>{if(!res.headersSent)res.writeHead(502);res.end()});req.on("aborted",()=>u.destroy());res.on("close",()=>{if(!res.writableEnded)u.destroy()});req.pipe(u)});
await bounded(new Promise((resolve,reject)=>{proxy.once("error",reject);proxy.listen(19492,"127.0.0.1",resolve)}),5000,"TLS proxy start");
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit",detached:process.platform!=="win32"});
const childExited=new Promise(resolve=>{web.once("exit",resolve);web.once("error",resolve)});
const signalWeb=signal=>{if(!web.pid||web.exitCode!==null||web.signalCode!==null)return;try{if(process.platform==="win32")web.kill(signal);else process.kill(-web.pid,signal)}catch(error){if(error.code!=="ESRCH")throw error}};
const deadline=setTimeout(()=>{console.error("FREE_ENROLLMENT_HARNESS_DEADLINE");try{signalWeb("SIGKILL")}finally{proxy.closeAllConnections();process.exit(1)}},150000);
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/academy",{signal:AbortSignal.timeout(2000)})).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready,"Next did not become ready");console.log("FREE_ENROLLMENT_STAGE_NEXT_READY");
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"],timeout:20000});
 try{for(const width of [390,1440]){
  const course=f["course"+width],old=f["old"+width],current=f["new"+width],cookie=f["buyer"+width],owner=f["buyerID"+width];
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();page.setDefaultTimeout(15000);page.on("pageerror",error=>console.error("FREE_ENROLLMENT_PAGE_ERROR",width,error.name,error.message.slice(0,200)));
   await page.goto(tlsBase+"/academy?tab=catalog#course-"+course,{waitUntil:"domcontentloaded"});
   // The live catalog card is produced after the canonical public API read, unlike a generic network-idle signal that unrelated owner reads can postpone.
   const card=page.locator("#course-"+course);await card.getByText("Версия 1",{exact:true}).waitFor();
   console.log("FREE_ENROLLMENT_STAGE_CATALOG",width);
   const published=await fetch(api+"/v1/academy/courses/"+course+"/versions/"+current+"/publish",{method:"POST",headers:{Cookie:f.author,"Content-Type":"application/json"},body:"{}",signal:AbortSignal.timeout(10000)});
   assert.equal(published.status,200,await published.text());
   const path="/v1/academy/courses/"+course+"/enroll-free";
   let stale=0,writes=0,reads=0,firstReadFailure=width===1440,committed=false;
   let routeFailure;
   await page.route(url=>url.pathname===path,async route=>{
    try{const req=route.request();assert.equal(req.headers()["x-academy-identity"],owner);
    if(req.method()==="POST"){
     const body=req.postDataJSON();
     if(body.version_id===old){stale++;const response=await route.fetch({timeout:10000});assert.equal(response.status(),409);await route.fulfill({response});return;}
     writes++;assert.deepEqual(body,{version_id:current});
     const response=await route.fetch({timeout:10000});assert.equal(response.status(),201);
     const receipt=await response.json();assert.equal(receipt.version_id,current);assert.equal(receipt.identity_id,owner);committed=true;
     await route.abort("failed");return;
    }
    reads++;assert.equal(new URL(req.url()).searchParams.get("version_id"),current);
    if(firstReadFailure){firstReadFailure=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});return;}
    await route.continue();
    }catch(error){routeFailure??=error;console.error("FREE_ENROLLMENT_ROUTE_FAILURE",width,error.name,error.message.slice(0,400));await route.abort("failed").catch(()=>{});}
   });
   const checkRoute=()=>{if(routeFailure)throw routeFailure};
   await card.getByRole("button",{name:"Начать бесплатно"}).click();
   await page.getByText("Условия или версия курса изменились. Выберите актуальную версию повторно.",{exact:true}).waitFor();checkRoute();console.log("FREE_ENROLLMENT_STAGE_STALE_DENIED",width);
   await card.getByText("Версия 2",{exact:true}).waitFor();
   await card.getByRole("button",{name:"Начать бесплатно"}).click();
   if(width===1440)await page.getByRole("button",{name:"Проверить зачисление"}).click();
   await page.getByText("Browser free course "+width+" second lesson",{exact:true}).waitFor();
   checkRoute();assert.equal(stale,1);assert.equal(writes,1);assert.ok(committed);assert.equal(reads,width===1440?2:1);
   const nativeRequest=async(path,body,headers)=>{assert.equal(body,undefined,"native recovery must be read only");const r=await fetch(api+path,{headers:{...headers,Cookie:cookie},signal:AbortSignal.timeout(10000)});assert.ok(r.ok);return r.json()};
   const nativeReceipt=await confirmFreeEnrollment(freeEnrollmentIntent(owner,course,current),nativeRequest,()=>true,true);
   assert.equal(nativeReceipt.version_id,current);assert.equal(nativeReceipt.course_id,course);
   console.log("REAL_WEB_EXACT_FREE_ENROLLMENT_OK",width);
   console.log("REAL_SIGNED_NATIVE_FREE_ENROLLMENT_READBACK_OK",width);
  }catch(error){console.error("FREE_ENROLLMENT_JOURNEY_FAILURE",width,error.name,error.message.slice(0,500));throw error}finally{await bounded(context.close(),5000,"context close")}
 }}finally{await bounded(browser.close(),7000,"browser close")}
}finally{
 try{signalWeb("SIGTERM");try{await bounded(childExited,5000,"Next exit")}catch{signalWeb("SIGKILL");await bounded(childExited,3000,"Next kill exit")}}
 finally{proxy.closeAllConnections();await bounded(new Promise(r=>proxy.close(r)),5000,"TLS proxy close");rmSync(temp,{recursive:true,force:true});clearTimeout(deadline)}
}
