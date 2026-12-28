import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readPersonalSessionJSON,readPersonalBookingScope} from "../../mobile/src/client-personal-session.ts";
import {parseBookingNotices,bookingNoticeDeliveryLines,bookingNoticePath,bookingNoticeHistoryEndpoint,bookingNoticeHistoryRequest,parseBookingNoticeHistory,bookingNoticeHistoryDeliveryLines} from "../../../packages/contracts/src/booking-notices.ts";
const api=process.env.APGIC_NOTICE_TEST_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_NOTICE_TEST_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=async(actor,identity)=>{
 const res=await readPersonalSessionJSON({baseURL:api,sessionCookie:actor},bookingNoticePath,{headers:{"X-Booking-Notice-Identity":identity}},()=>true);
 assert.equal(res.status,200);return parseBookingNotices(res.value,identity);
};
if(!fixture.waitlist){
 const owner=await native(fixture.owner,fixture.ownerID),seller=await native(fixture.seller,fixture.sellerID),foreign=await native(fixture.foreign,fixture.foreignID);
 assert.equal(owner.items[0].purpose,"BOOKING_CANCELLED");
 assert.equal(seller.items[0].purpose,"BOOKING_CANCELLED_SPECIALIST");
 assert.equal(foreign.items.length,0);
 assert.ok(bookingNoticeDeliveryLines(owner.items[0]).some(x=>x.includes("доставка не подтверждена")));
}
const history=async(actor,identity,role,after="")=>{
 const session={baseURL:api,sessionCookie:actor};
 assert.equal((await readPersonalBookingScope(session,()=>true,undefined,undefined,identity)).identity_id,identity);
 const request=bookingNoticeHistoryRequest(role,identity,after);
 const res=await readPersonalSessionJSON(session,request.path,request.init,()=>true);
 assert.equal(res.status,200);
 assert.equal((await readPersonalBookingScope(session,()=>true,undefined,undefined,identity)).identity_id,identity);
 return parseBookingNoticeHistory(res.value,identity,role,after);
};
const ownHistory=await history(fixture.owner,fixture.ownerID,"CLIENT");
if(fixture.waitlist){
 assert.equal(ownHistory.items.length,50);assert.equal(ownHistory.next_cursor,ownHistory.items.at(-1).notice_id);
 const older=await history(fixture.owner,fixture.ownerID,"CLIENT",ownHistory.next_cursor);
 assert.equal(older.items.length,3);assert.equal(older.next_cursor??"","");
 const all=[...ownHistory.items,...older.items];assert.equal(new Set(all.map(x=>x.notice_id)).size,53);
 assert.ok(all.every(x=>x.subject_kind==="WAITLIST"&&x.purpose==="WAITLIST_AVAILABLE"&&x.recipient_role==="CLIENT"));
 assert.equal((await history(fixture.owner,fixture.ownerID,"SPECIALIST")).items.length,0);
}else{
 const sellerHistory=await history(fixture.seller,fixture.sellerID,"SPECIALIST");
 assert.equal(ownHistory.items[0].purpose,"BOOKING_CANCELLED");
 assert.equal(sellerHistory.items[0].purpose,"BOOKING_CANCELLED_SPECIALIST");
 assert.equal((await history(fixture.seller,fixture.sellerID,"CLIENT")).items.length,0);
}
assert.equal((await history(fixture.foreign,fixture.foreignID,"CLIENT")).items.length,0);
await assert.rejects(readPersonalBookingScope({baseURL:api,sessionCookie:fixture.foreign},()=>true,undefined,undefined,fixture.ownerID),/PERSONAL_SCOPE_SESSION_LOST/);
const foreignRequest=bookingNoticeHistoryRequest("CLIENT",fixture.ownerID);
assert.equal((await readPersonalSessionJSON({baseURL:api,sessionCookie:fixture.foreign},foreignRequest.path,foreignRequest.init,()=>true)).status,403);
if(!fixture.waitlist)assert.ok(bookingNoticeHistoryDeliveryLines(ownHistory.items[0]).some(x=>x.includes("доставка не подтверждена")));
console.log(fixture.waitlist?"REAL_SIGNED_NATIVE_WAITLIST_NOTICE_OK":"REAL_SIGNED_NATIVE_BOOKING_NOTICE_OK");
const port=43379,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43380";
const temp=mkdtempSync(join(tmpdir(),"apg-notice-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u);});
await new Promise(r=>proxy.listen(43380,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);};
   await setCookie(fixture.owner);
   const page=await context.newPage();let noticeReads=0;
   page.on("request",r=>{if(new URL(r.url()).pathname===bookingNoticeHistoryEndpoint)noticeReads++;});
   await page.goto(tlsBase+"/personal");
   const panel=page.getByRole("region",{name:"История уведомлений о записях"});
   await panel.getByRole("button",{name:"Обновить уведомления"}).waitFor();
   await page.waitForTimeout(150);assert.equal(noticeReads,0);
   const title=fixture.waitlist?"Ранее найдено подходящее время":"Запись отменена";
   assert.equal(await panel.getByText(title,{exact:true}).count(),0);
   await panel.getByRole("button",{name:"Обновить уведомления"}).click();
   if(fixture.waitlist){
    const entries=panel.getByText(title,{exact:true});
    await panel.getByText("Страница 1",{exact:true}).waitFor();assert.equal(await entries.count(),50);
    await panel.getByRole("button",{name:"Более ранние уведомления"}).click();
    await panel.getByText("Страница 2",{exact:true}).waitFor();assert.equal(await entries.count(),3);
    assert.equal(await panel.getByText("История листа ожидания. Наличие времени сейчас не подтверждено.",{exact:true}).count(),3);
    assert.equal(await panel.getByRole("button",{name:"Принять время"}).count(),0);
    assert.equal(await panel.getByRole("button",{name:"Более ранние уведомления"}).isDisabled(),true);
    await panel.getByRole("button",{name:"Более новые уведомления"}).click();
    await panel.getByText("Страница 1",{exact:true}).waitFor();assert.equal(await entries.count(),50);
   }else{
   await panel.getByText("Запись отменена",{exact:true}).waitFor();
   await panel.getByText(/доставка не подтверждена/).waitFor();
   await panel.getByText(/Доставка подтверждена/).waitFor();
   }
   const beforeSwitch=noticeReads;
   await setCookie(fixture.foreign);
   await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await panel.getByText(title,{exact:true}).first().waitFor({state:"detached"});
   await panel.getByRole("button",{name:"Обновить уведомления"}).waitFor();
   assert.equal(noticeReads,beforeSwitch);
   await panel.getByRole("button",{name:"Обновить уведомления"}).click();
   await panel.getByText("Нет уведомлений о записях в показанной истории.").waitFor();
   assert.equal(await panel.getByText(title,{exact:true}).count(),0);
   if(fixture.waitlist){console.log("REAL_SIGNED_WEB_WAITLIST_NOTICE_OK",viewport.width);continue;}
   const beforeSpecialist=noticeReads;
   await setCookie(fixture.seller);await page.goto(tlsBase+"/specialist");
   await page.getByRole("button",{name:"Консультации",exact:true}).click();
   await panel.getByRole("button",{name:"Обновить уведомления"}).waitFor();
   assert.equal(noticeReads,beforeSpecialist);
   await panel.getByRole("button",{name:"Обновить уведомления"}).click();
   await panel.getByText("Запись клиента отменена",{exact:true}).waitFor();
   assert.equal(await panel.getByText("Запись отменена",{exact:true}).count(),0);
   console.log("REAL_SIGNED_WEB_BOOKING_NOTICE_OK",viewport.width);
  }finally{await context.close();}
 }
 }finally{await browser.close();}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true});}
