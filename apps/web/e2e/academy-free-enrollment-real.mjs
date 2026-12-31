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
const port=19491,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:19492";
const temp=mkdtempSync(join(tmpdir(),"apg-free-enrollment-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(19492,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/academy")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const course=f["course"+width],old=f["old"+width],current=f["new"+width],cookie=f["buyer"+width],owner=f["buyerID"+width];
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();await page.goto(tlsBase+"/academy?tab=catalog#course-"+course);
   const card=page.locator("#course-"+course);await card.getByText("Версия 1",{exact:true}).waitFor();
   const published=await fetch(api+"/v1/academy/courses/"+course+"/versions/"+current+"/publish",{method:"POST",headers:{Cookie:f.author,"Content-Type":"application/json"},body:"{}"});
   assert.equal(published.status,200,await published.text());
   const path="/v1/academy/courses/"+course+"/enroll-free";
   let stale=0,writes=0,reads=0,firstReadFailure=width===1440,committed=false;
   await page.route(url=>url.pathname===path,async route=>{
    const req=route.request();assert.equal(req.headers()["x-academy-identity"],owner);
    if(req.method()==="POST"){
     const body=req.postDataJSON();
     if(body.version_id===old){stale++;const response=await route.fetch();assert.equal(response.status(),409);await route.fulfill({response});return;}
     writes++;assert.deepEqual(body,{version_id:current});
     const response=await route.fetch();assert.equal(response.status(),201);
     const receipt=await response.json();assert.equal(receipt.version_id,current);assert.equal(receipt.identity_id,owner);committed=true;
     await route.abort("failed");return;
    }
    reads++;assert.equal(new URL(req.url()).searchParams.get("version_id"),current);
    if(firstReadFailure){firstReadFailure=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});return;}
    await route.continue();
   });
   await card.getByRole("button",{name:"Начать бесплатно"}).click();
   await page.getByText("Условия или версия курса изменились. Выберите актуальную версию повторно.",{exact:true}).waitFor();
   await card.getByText("Версия 2",{exact:true}).waitFor();
   await card.getByRole("button",{name:"Начать бесплатно"}).click();
   if(width===1440)await page.getByRole("button",{name:"Проверить зачисление"}).click();
   await page.getByText("Browser free course "+width+" second lesson",{exact:true}).waitFor();
   assert.equal(stale,1);assert.equal(writes,1);assert.ok(committed);assert.equal(reads,width===1440?2:1);
   const nativeRequest=async(path,body,headers)=>{assert.equal(body,undefined,"native recovery must be read only");const r=await fetch(api+path,{headers:{...headers,Cookie:cookie}});assert.ok(r.ok);return r.json()};
   const nativeReceipt=await confirmFreeEnrollment(freeEnrollmentIntent(owner,course,current),nativeRequest,()=>true,true);
   assert.equal(nativeReceipt.version_id,current);assert.equal(nativeReceipt.course_id,course);
   console.log("REAL_WEB_EXACT_FREE_ENROLLMENT_OK",width);
   console.log("REAL_SIGNED_NATIVE_FREE_ENROLLMENT_READBACK_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
