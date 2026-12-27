import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readNativeCoursePurchases,readNativePersonalCoursePurchases,readNativePersonalCourseOrder} from "../../mobile/src/mobile-academy-purchase.ts";
const api=process.env.APGIC_ACADEMY_RECOVERY_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_ACADEMY_RECOVERY_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const active=fixture.phase==="ACCESS_ACTIVE";
const label=fixture.phase==="RESTORE_ELIGIBLE"?"Доступ ожидает автоматического восстановления по исходной подтверждённой покупке. Повторно платить не нужно.":fixture.phase==="ACCESS_REVOKED"?"Доступ к курсу отозван. Автоматическое восстановление недоступно.":"Доступ к курсу подтверждён.";
const session={baseURL:api,sessionCookie:fixture.owner};
const history=await readNativePersonalCoursePurchases(session,fixture.ownerID,"",()=>true);
assert.equal(history.orders[0].access_recovery_state,fixture.phase);assert.equal(history.orders[0].attempt_id,fixture.attempt);
const exact=await readNativePersonalCourseOrder(session,fixture.ownerID,fixture.order,()=>true);
assert.equal(exact.access_recovery_state,fixture.phase);assert.equal(exact.payment_verified,true);assert.ok(exact.capture_confirmed_at);assert.equal(exact.entitlement_active,active);
if(active||fixture.phase==="ACCESS_REVOKED")assert.equal(exact.entitlement_id,fixture.entitlement);else assert.equal(exact.entitlement_id,undefined);
await assert.rejects(readNativePersonalCourseOrder({baseURL:api,sessionCookie:fixture.foreign},fixture.ownerID,fixture.order,()=>true),error=>error?.status===403);
await assert.rejects(readNativePersonalCoursePurchases({baseURL:api,sessionCookie:fixture.foreign},fixture.foreignID,fixture.order,()=>true),error=>error?.status===404);
console.log("REAL_NATIVE_ACADEMY_ACCESS_RECOVERY_OK",fixture.phase);
const port=43386,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43387";
const temp=mkdtempSync(join(tmpdir(),"apg-academy-recovery-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43387,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await context.route("**/*",route=>{if(new URL(route.request().url()).origin!==tlsBase)return route.abort();if(new URL(route.request().url()).pathname.startsWith("/v1/academy/bank/orders"))assert.equal(route.request().method(),"GET");return route.continue()});
   await setCookie(fixture.owner);const page=await context.newPage();await page.goto(tlsBase+"/personal");
   const panel=page.getByRole("region",{name:"Мои покупки курсов"});await panel.getByText(fixture.courseTitle,{exact:true}).waitFor();await panel.getByRole("link",{name:"Детали исходной покупки"}).click();
   const detail=page.getByRole("region",{name:"Детали покупки курса"});await detail.getByText(label,{exact:true}).waitFor();
   await detail.getByText("Номер исходного заказа: "+fixture.order,{exact:true}).waitFor();await detail.getByText("Номер попытки оплаты для поддержки: "+fixture.attempt,{exact:true}).waitFor();await detail.getByText(/Подтверждённое списание:/).waitFor();await detail.getByText(/Фискальный чек не подтверждён/).waitFor();
   assert.equal(await detail.getByRole("link",{name:"Продолжить оплату"}).count(),0);assert.equal(await detail.getByRole("link",{name:"Перейти к курсу"}).count(),active?1:0);
   // Reopen the original order in a fresh page (same account, no local state).
   const fresh=await context.newPage();await fresh.goto(tlsBase+"/personal?course-order="+fixture.order+"#course-purchase-detail");await fresh.getByRole("region",{name:"Детали покупки курса"}).getByText(label,{exact:true}).waitFor();await fresh.close();
   await setCookie(fixture.foreign);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await detail.getByText(fixture.courseTitle,{exact:true}).waitFor({state:"detached"});
   const foreign=await context.newPage();try{await foreign.goto(tlsBase+"/personal?course-order="+fixture.order+"#course-purchase-detail");await foreign.getByRole("region",{name:"Детали покупки курса"}).getByRole("alert").waitFor();assert.equal(await foreign.getByText(fixture.courseTitle,{exact:true}).count(),0)}finally{await foreign.close()}
   console.log("REAL_WEB_ACADEMY_ACCESS_RECOVERY_OK",fixture.phase,width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
