import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readNativeCoursePurchases,readNativePersonalCoursePurchases,readNativePersonalCourseOrder,openNativePurchasedCourse} from "../../mobile/src/mobile-academy-purchase.ts";
import {academyBankNoticeLabels,academyBankNoticeDeliveryLabel} from "../../../packages/contracts/src/academy-bank-purchase.ts";
const api=process.env.APGIC_ACADEMY_NOTICE_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_ACADEMY_NOTICE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const refund=fixture.phase==="REFUNDED",coldNative=fixture.phase==="COLD_NATIVE";assert.ok(refund||coldNative||fixture.phase==="OPEN_COURSE");
const phase=coldNative?"OPEN_COURSE":fixture.phase;
if(!coldNative&&fixture.catalogBeyond==="1"){
 const rawCatalog=await fetch(api+"/v1/academy/courses",{cache:"no-store"});
 assert.ok(rawCatalog.ok);const page=await rawCatalog.json();
 assert.equal(page.courses.length,100);assert.ok(page.next_cursor);assert.ok(!page.courses.some(c=>c.id===fixture.courseID));
 console.log("REAL_PURCHASE_COURSE_BEYOND_FIRST_CATALOG_OK");
}
const noticeCount=refund?4:3;
const expectedNotices=Object.entries(academyBankNoticeLabels).filter(([purpose])=>refund||purpose!=="ACADEMY_REFUND_CONFIRMED").map(([,label])=>label);
const native=cookie=>readNativeCoursePurchases(async(path,method)=>{
 assert.equal(method,"GET");const res=await fetch(api+path,{method,headers:{Cookie:cookie},cache:"no-store"});
 assert.equal(res.status,200);return await res.json();
});
const first=await native(fixture.owner);
assert.equal(first.identity_id,fixture.ownerID);assert.equal(first.orders.length,1);assert.equal(first.orders[0].order_id,fixture.order);
assert.equal(first.orders[0].notices.length,noticeCount);assert.equal(first.orders[0].next_action,phase);
assert.ok(first.orders[0].notices.every(n=>n.delivery_state==="TRANSPORT_NOT_CONFIGURED"));
assert.equal((await native(fixture.foreign)).orders.length,0);
const personalSession={baseURL:api,sessionCookie:fixture.owner};
const personal=await readNativePersonalCoursePurchases(personalSession,fixture.ownerID,"",()=>true);
assert.equal(personal.orders[0].order_id,fixture.order);
const exact=await readNativePersonalCourseOrder(personalSession,fixture.ownerID,fixture.order,()=>true);
assert.equal(exact.next_action,phase);assert.equal(exact.refund_verified,refund);assert.equal(exact.entitlement_active,!refund);
await assert.rejects(readNativePersonalCourseOrder({baseURL:api,sessionCookie:fixture.foreign},fixture.ownerID,fixture.order,()=>true),error=>error?.status===403);
const foreignExact=await fetch(api+"/v1/academy/bank/orders/"+fixture.order,{headers:{Cookie:fixture.foreign,"X-Checkout-Identity":fixture.ownerID}});
assert.equal(foreignExact.status,403);assert.equal(foreignExact.headers.get("Cache-Control"),"private, no-store");
const foreignOwn=await fetch(api+"/v1/academy/bank/orders/"+fixture.order,{headers:{Cookie:fixture.foreign,"X-Checkout-Identity":fixture.foreignID}});
assert.equal(foreignOwn.status,404);assert.equal(foreignOwn.headers.get("Cache-Control"),"private, no-store");
console.log("REAL_SIGNED_NATIVE_ACADEMY_ORDER_NOTICE_OK");
console.log("REAL_SIGNED_NATIVE_PERSONAL_ORDER_DETAIL_OK");
let enrollmentWrites=0;
const nativePurchaseRequest=cookie=>async(path,method,body,headers,signal)=>{
 if(method==="POST"){
  enrollmentWrites++;assert.equal(path,"/v1/academy/courses/"+fixture.courseID+"/enroll-purchase");
  assert.equal(headers["X-Checkout-Identity"],fixture.ownerID);assert.deepEqual(body,{order_id:fixture.order,entitlement_id:exact.entitlement_id,version_id:fixture.originalVersion});
 }
 const res=await fetch(api+path,{method,headers:{Cookie:cookie,"Content-Type":"application/json",...headers},cache:"no-store",signal,...(body===undefined?{}:{body:JSON.stringify(body)})});
 const value=await res.json();if(!res.ok)throw Object.assign(Error("Native exact request denied"),{status:res.status,code:value?.code});return value;
};
if(coldNative){
 let reads=0;
 const lost=await openNativePurchasedCourse(async(path,method,body,headers,signal)=>{
  try{
   const value=await nativePurchaseRequest(fixture.owner)(path,method,body,headers,signal);
   if(method==="POST")throw Error("discarded actual committed enrollment response");
   if(path.includes("/enroll-purchase?")){reads++;assert.equal(new URL(api+path).searchParams.get("version_id"),fixture.originalVersion);}
   return value;
  }catch(error){if(path.includes("/enroll-purchase?")&&error?.status===404)reads++;throw error;}
 },fixture.order,fixture.courseID,fixture.ownerID,()=>true);
 assert.equal(lost.version_id,fixture.originalVersion);assert.equal(enrollmentWrites,1);assert.equal(reads,2);
 const replay=await openNativePurchasedCourse(nativePurchaseRequest(fixture.owner),fixture.order,fixture.courseID,fixture.ownerID,()=>true);
 assert.equal(replay.id,lost.id);assert.equal(enrollmentWrites,1);
 console.log("REAL_SIGNED_NATIVE_PURCHASE_LOST_ACK_READBACK_OK");
 process.exit(0);
}
if(refund){
 await assert.rejects(openNativePurchasedCourse(nativePurchaseRequest(fixture.owner),fixture.order,fixture.courseID,fixture.ownerID,()=>true));
 assert.equal(enrollmentWrites,0);
}else{
 const opened=await openNativePurchasedCourse(nativePurchaseRequest(fixture.owner),fixture.order,fixture.courseID,fixture.ownerID,()=>true);
 assert.equal(opened.identity_id,fixture.ownerID);assert.equal(opened.entitlement_id,exact.entitlement_id);assert.equal(opened.version_id,fixture.originalVersion);
 const replay=await openNativePurchasedCourse(nativePurchaseRequest(fixture.owner),fixture.order,fixture.courseID,fixture.ownerID,()=>true);
 assert.equal(replay.id,opened.id);assert.equal(enrollmentWrites,0);
 console.log("REAL_SIGNED_NATIVE_PURCHASE_HISTORICAL_VERSION_OK");
 const lesson=await nativePurchaseRequest(fixture.owner)("/v1/academy/enrollments/"+opened.id+"/learn","GET");
 assert.ok(lesson.lessons.some(l=>l.body==="Synthetic test lesson"));
}
const beforeForeign=enrollmentWrites;
await assert.rejects(openNativePurchasedCourse(nativePurchaseRequest(fixture.foreign),fixture.order,fixture.courseID,fixture.ownerID,()=>true));
assert.equal(enrollmentWrites,beforeForeign);
console.log("REAL_SIGNED_NATIVE_PURCHASE_TO_LESSON_OK",fixture.phase);

const port=43395,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43396";
const temp=mkdtempSync(join(tmpdir(),"apg-academy-notice-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43396,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);const page=await context.newPage();
   await page.route("**/v1/academy/bank/orders**",route=>{assert.equal(route.request().method(),"GET");return route.continue()});
   await page.goto(tlsBase+"/personal");
   const panel=page.getByRole("region",{name:"Мои покупки курсов"});
   await panel.getByText(fixture.courseTitle,{exact:true}).waitFor();
   await panel.getByText("Уведомления по покупке ("+noticeCount+")",{exact:true}).click();
   for(const label of expectedNotices)await panel.getByText(label,{exact:true}).waitFor();
   assert.equal(await panel.getByText(academyBankNoticeDeliveryLabel,{exact:true}).count(),noticeCount);
   assert.equal(await panel.getByText("Уведомление доставлено",{exact:false}).count(),0);
   await panel.getByRole("link",{name:"Детали исходной покупки"}).click();
   const detail=page.getByRole("region",{name:"Детали покупки курса"});
   await detail.getByText(fixture.courseTitle,{exact:true}).waitFor();
   if(refund)await detail.getByText("Возврат подтверждён сервером.",{exact:true}).waitFor();
   await detail.getByText("Доступ к курсу: "+(refund?"не подтверждён":"подтверждён"),{exact:true}).waitFor();
   await detail.getByText(/Фискальный чек не подтверждён/).waitFor();
   assert.equal(await detail.getByRole("link",{name:"Продолжить оплату"}).count(),0);
   if(refund)assert.equal(await detail.getByRole("link",{name:"Перейти к курсу"}).count(),0);
   else{
    const open=detail.getByRole("link",{name:"Перейти к курсу"});
    assert.equal(await open.getAttribute("href"),"/academy?tab=catalog&course-order="+fixture.order+"#course-"+fixture.courseID);
    await open.click();
    const card=page.locator("#course-"+fixture.courseID);
    await card.getByRole("button",{name:"Начать обучение"}).waitFor();
    // Actual historical read after the author's later publication. Neither
    // opening the card nor repeating the history read may add an enrollment.
    let writes=0,reads=0;
    await page.route("**/v1/academy/courses/*/enroll-purchase*",async route=>{
     const req=route.request();assert.equal(req.headers()["x-checkout-identity"],fixture.ownerID);
     if(req.method()==="POST"){writes++;await route.abort();return;}
     reads++;const u=new URL(req.url());assert.equal(u.searchParams.get("order_id"),fixture.order);assert.equal(u.searchParams.get("entitlement_id"),exact.entitlement_id);
     const confirmed=await route.fetch();assert.ok(confirmed.ok());const enrollment=await confirmed.json();assert.equal(enrollment.version_id,fixture.originalVersion);
     await route.fulfill({response:confirmed});
    });
    await card.getByRole("button",{name:"Начать обучение"}).click();
    await page.getByText("Право на обучение подтверждено.",{exact:true}).waitFor();
    assert.equal(writes,0);assert.equal(reads,1);
    console.log("REAL_SIGNED_WEB_PURCHASE_HISTORICAL_VERSION_OK",viewport.width);
    await page.goto(tlsBase+"/personal?course-order="+fixture.order+"#course-purchase-detail");
    await page.getByRole("region",{name:"Детали покупки курса"}).getByText(fixture.courseTitle,{exact:true}).waitFor();
   }
   await context.clearCookies();await setCookie(fixture.foreign);
   await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
   await panel.getByText(fixture.courseTitle,{exact:true}).waitFor({state:"detached"});
   assert.equal(await page.getByText(academyBankNoticeDeliveryLabel,{exact:true}).count(),0);
   // A same-document hash navigation can retain the intentionally revoked
   // old surface. Test direct deep-link reopening as a genuinely fresh page.
   const foreignPage=await context.newPage();
   try{
    await foreignPage.goto(tlsBase+"/personal?course-order="+fixture.order+"#course-purchase-detail");
    await foreignPage.getByRole("region",{name:"Детали покупки курса"}).getByRole("alert").waitFor();
    assert.equal(await foreignPage.getByText(fixture.courseTitle,{exact:true}).count(),0);
   }finally{await foreignPage.close();}
   console.log("REAL_SIGNED_WEB_ACADEMY_ORDER_NOTICE_OK",viewport.width);
   console.log("REAL_SIGNED_WEB_EXACT_ORDER_DETAIL_OK",fixture.phase,viewport.width);
  }finally{await context.close()}
 }
 }finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
