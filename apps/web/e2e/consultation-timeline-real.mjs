import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readConsultationTimeline} from "../../mobile/src/consultation-journey-client.ts";
import {consultationTimelineFactLabel} from "../../../packages/contracts/src/consultation-timeline.ts";

const api=process.env.APGIC_TIMELINE_ORIGIN, f=JSON.parse(process.env.APGIC_TIMELINE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native={baseURL:api,sessionCookie:f.ownerCookie,expectedIdentity:f.owner};
const timeline=await readConsultationTimeline(native,f.booking);
assert.equal(timeline.booking_state,"COMPLETED");assert.equal(timeline.consultation_state,"COMPLETED");
assert.equal(timeline.recovery[0].action,"FALLBACK_PROVIDER");
assert.ok(timeline.facts.some(x=>consultationTimelineFactLabel(x)==="Связь восстановлена"));
await assert.rejects(readConsultationTimeline({...native,sessionCookie:f.foreignCookie},f.booking),/CONSULT_SESSION_REQUIRED/);
await assert.rejects(readConsultationTimeline({baseURL:api,sessionCookie:f.foreignCookie},f.booking),/CONSULT_NOT_FOUND/);
console.log("REAL_SIGNED_NATIVE_CONSULTATION_TIMELINE_OK");

const port=43391,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43392";
const temp=mkdtempSync(join(tmpdir(),"apg-consultation-timeline-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43392,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/bookings/"+f.booking)).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const setCookie=async value=>{const split=value.indexOf("=");await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(f.ownerCookie);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();await page.goto(tlsBase+"/bookings/"+f.booking);
   const panel=page.getByRole("region",{name:"Хронология сеанса"});
   const read=panel.getByRole("button",{name:"Проверить историю сеанса"});
   await read.click();await panel.getByText("Связь восстановлена",{exact:false}).waitFor();await panel.getByText("Резервный медиапровайдер",{exact:false}).waitFor();
   assert.equal(await panel.getByText("provider-evidence/",{exact:false}).count(),0);
   let release,received;const delayed=new Promise(r=>{release=r});const waiting=new Promise(r=>{received=r});
   await page.route("**/v1/consultations/"+f.booking+"/timeline",async route=>{
    const response=await route.fetch({maxRedirects:0});assert.equal(response.status(),200);received();await delayed;await route.fulfill({response});
   },{times:1});
   await read.click();await waiting;
   await setCookie(f.foreignCookie);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   release();await read.waitFor();await page.waitForTimeout(300);
   assert.equal(await panel.getByText("Связь восстановлена",{exact:false}).count(),0);
   await read.click();await panel.getByText("Подтверждённой истории медиасеанса пока нет.",{exact:true}).waitFor();
   console.log("REAL_SIGNED_WEB_CONSULTATION_TIMELINE_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
