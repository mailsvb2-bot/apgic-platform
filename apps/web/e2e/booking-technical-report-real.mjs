import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readBookingReportJourney} from "../../../packages/contracts/src/booking-service-report.ts";
import {readPersonalSessionJSON} from "../../mobile/src/client-personal-session.ts";
const api=process.env.APGIC_BOOKING_REPORT_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_BOOKING_REPORT_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=(cookie,kind,role="CLIENT")=>readBookingReportJourney(fixture.booking,kind,(path,init)=>readPersonalSessionJSON({baseURL:api,sessionCookie:cookie},path,init??{},()=>true),undefined,role);
const first=await native(fixture.owner);
assert.equal(first.reports.length,0);assert.equal(first.technical_failure_eligible,true);
await assert.rejects(native(fixture.foreign),/BOOKING_REPORT_DENIED/);
const sellerFirst=await native(fixture.seller,undefined,"SPECIALIST");
assert.equal(sellerFirst.reports.length,0);assert.equal(sellerFirst.reporter_role,"SPECIALIST");
await assert.rejects(native(fixture.owner,undefined,"SPECIALIST"),/BOOKING_REPORT_DENIED/);
await assert.rejects(native(fixture.seller,undefined,"CLIENT"),/BOOKING_REPORT_DENIED/);
await assert.rejects(native(fixture.seller,"COMPLAINT","SPECIALIST"),/BOOKING_REPORT_DENIED/);
console.log("REAL_NATIVE_TECHNICAL_REPORT_READBACK_OK");
const port=43391,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43392";
const temp=mkdtempSync(join(tmpdir(),"apg-booking-report-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43392,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 let writes=0;
 try{
 for(const role of ["CLIENT","SPECIALIST"])for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(role==="CLIENT"?fixture.owner:fixture.seller);const page=await context.newPage();
   await page.route(role==="CLIENT"?"**/v1/booking-service-reports":"**/v1/specialist/booking-technical-reports",async route=>{
    if(route.request().method()!=="POST")return route.continue();
    writes++;assert.equal(route.request().postDataJSON().kind,"TECHNICAL_FAILURE");
    const result=await route.fetch();assert.equal(result.status(),200);await route.abort("failed");
   });
   await page.goto(tlsBase+(role==="CLIENT"?"/bookings/":"/specialist/consultations/")+fixture.booking);
   const panel=page.getByRole("region",{name:"Обращение по записи"});
   await panel.getByRole("button",{name:"Проверить обращения"}).click();
   if(viewport.width===1440){
    if(role==="SPECIALIST"){await panel.getByLabel("Тип обращения").waitFor();assert.equal(await panel.locator("select option").count(),1);}
    await panel.getByLabel("Тип обращения").selectOption("TECHNICAL_FAILURE");
    await panel.getByRole("button",{name:"Зарегистрировать обращение"}).click();
   }
   await panel.getByText("Запрос разбора зарегистрирован. Решение ещё не принято.",{exact:true}).waitFor();
   assert.equal(await panel.getByText("private-synthetic-evidence",{exact:false}).count(),0);
   await context.clearCookies();await setCookie(role==="CLIENT"?fixture.seller:fixture.owner);
   await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
   await panel.getByRole("alert").waitFor();
   assert.equal(await panel.getByText("Номер обращения:",{exact:false}).count(),0);
   console.log("REAL_WEB_TECHNICAL_REPORT_JOURNEY_OK",role,viewport.width);
  }finally{await context.close()}
 }
 assert.equal(writes,2);
 }finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
const verified=await native(fixture.owner,"TECHNICAL_FAILURE");
assert.equal(verified.reports.length,1);assert.equal(verified.reports.find(r=>r.kind==="TECHNICAL_FAILURE").state,"RECEIVED");
const sellerVerified=await native(fixture.seller,"TECHNICAL_FAILURE","SPECIALIST");
assert.equal(sellerVerified.reports.length,1);assert.notEqual(sellerVerified.reports[0].id,verified.reports[0].id);
assert.equal(sellerVerified.reports[0].state,"RECEIVED");
console.log("REAL_NATIVE_TECHNICAL_REPORT_REPLAY_OK");
