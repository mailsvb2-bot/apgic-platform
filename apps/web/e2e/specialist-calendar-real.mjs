import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {nativeScheduleRequest,nativeReadSchedulePolicy,nativeReadCalendarEntries} from "../../mobile/src/native-specialist-availability-client.ts";
import {readNativeSpecialistCalendarOwner,readNativeSpecialistCalendarWorkspace} from "../../mobile/src/native-specialist-workspace.ts";
import {calendarLocalISO,calendarLocalDateTime,calendarDateLabel,calendarExactRange,exactCurrentSlot} from "../../../packages/contracts/src/specialist-calendar.ts";
const api=process.env.APGIC_SPECIALIST_CALENDAR_ORIGIN,fixture=JSON.parse(process.env.APGIC_SPECIALIST_CALENDAR_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const zone="Europe/Moscow",identity=fixture.ownerID,session={baseURL:api,sessionCookie:fixture.owner},current=()=>true;
const endOf=from=>new Date(Date.parse(from)+40*60000).toISOString();
const nativeRead=async from=>nativeReadCalendarEntries(session,identity,current,calendarExactRange(from));
const exact=async from=>exactCurrentSlot(await nativeRead(from),fixture.offer,from,endOf(from));
const publicAt=async from=>{
 const res=await fetch(api+"/v1/specialists/"+fixture.profile+"/offers");
 assert.equal(res.status,200);const data=await res.json();
 return data.offers.some(o=>o.id===fixture.offer&&o.slots.some(s=>Date.parse(s.starts_at)===Date.parse(from)));
};
assert.equal(await readNativeSpecialistCalendarOwner(session,current),identity);
const signedWorkspace=await readNativeSpecialistCalendarWorkspace(session,undefined,current,identity);
assert.equal(signedWorkspace.identity_id,identity);assert.equal(signedWorkspace.calendar_timezone,zone);
const initialPolicy=await nativeReadSchedulePolicy(session,identity,current);assert.equal(initialPolicy.timezone,zone);
const nativePolicy={...initialPolicy,max_meetings:7};
assert.equal((await nativeScheduleRequest(session,"/v1/specialist/schedule-policy",identity,current,{method:"PUT",headers:{"Content-Type":"application/json"},body:JSON.stringify(nativePolicy)})).status,204);
assert.equal((await nativeReadSchedulePolicy(session,identity,current)).max_meetings,7);
const nativeStart=new Date(fixture.nativeStart).toISOString(),createPath="/v1/specialist/offers/"+fixture.offer+"/slots";
let sent=0;
await assert.rejects(nativeScheduleRequest(session,createPath,identity,current,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({starts_at:nativeStart,ends_at:endOf(nativeStart)})},async(url,init)=>{
 const res=await fetch(url,init);assert.equal(res.status,201);sent++;throw Error("synthetic lost ACK");
}),/synthetic lost ACK/);
const slot=await exact(nativeStart);assert.ok(slot);assert.equal(sent,1);assert.equal(await publicAt(nativeStart),true);
assert.equal((await nativeScheduleRequest(session,createPath,identity,current,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({starts_at:nativeStart,ends_at:endOf(nativeStart)})})).status,409);
assert.equal((await exact(nativeStart)).slot_id,slot.slot_id);
const moved=new Date(Date.parse(nativeStart)+90*60000).toISOString();
assert.equal((await nativeScheduleRequest(session,"/v1/specialist/slots/"+slot.slot_id,identity,current,{method:"PATCH",headers:{"Content-Type":"application/json"},body:JSON.stringify({starts_at:moved,ends_at:endOf(moved)})})).status,204);
assert.equal(await exact(nativeStart),null);const movedSlot=await exact(moved);assert.ok(movedSlot);assert.equal(await publicAt(moved),true);
await assert.rejects(nativeScheduleRequest({...session,sessionCookie:fixture.foreign},"/v1/specialist/slots/"+movedSlot.slot_id,identity,current,{method:"DELETE"}),/Сессия специалиста изменилась/);
assert.equal((await nativeScheduleRequest(session,"/v1/specialist/slots/"+movedSlot.slot_id,identity,current,{method:"DELETE"})).status,204);
assert.equal(await exact(moved),null);assert.equal(await publicAt(moved),false);
console.log("REAL_SIGNED_NATIVE_SPECIALIST_CALENDAR_OK");
const port=43391,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43392";
const temp=mkdtempSync(join(tmpdir(),"apg-specialist-calendar-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u);});
await new Promise(r=>proxy.listen(43392,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const [viewport,local] of [[{width:1440,height:900},fixture.webDesktopStart],[{width:390,height:844},fixture.webMobileStart]]){
  const context=await browser.newContext({viewport,timezoneId:"America/Los_Angeles",ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);};
   await setCookie(fixture.owner);
   const page=await context.newPage();await page.goto(tlsBase+"/specialist");
   await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Расписание"}).click();
   const panel=page.getByRole("region",{name:"Календарь и записи специалиста"});
   await panel.getByText("Часовой пояс рабочего календаря:",{exact:false}).waitFor();
   assert.match(await panel.getByText("Часовой пояс рабочего календаря:",{exact:false}).innerText(),/Europe\/Moscow/);
   await panel.getByRole("button",{name:"Настройки рабочего времени"}).click();
   const newLimit=viewport.width===1440?8:9;
   await panel.getByLabel("Максимум встреч в день").fill(String(newLimit));
   await panel.getByRole("button",{name:"Сохранить политику"}).click();
   await panel.getByText("Политика сохранена и подтверждена сервером.",{exact:true}).waitFor();
   assert.equal((await nativeReadSchedulePolicy(session,identity,current)).max_meetings,newLimit);
   await panel.getByRole("button",{name:"Добавить свободное время"}).click();
   const from=calendarLocalISO(local,zone), until=endOf(from);
   await panel.getByLabel("Услуга").selectOption(fixture.offer);
   await panel.getByLabel("Начало",{exact:true}).fill(local);
   await panel.getByLabel("Окончание",{exact:true}).fill(calendarLocalDateTime(until,zone).slice(0,16));
   let lost=0;
   await page.route("**/v1/specialist/offers/"+fixture.offer+"/slots",async(route)=>{
    if(route.request().method()==="POST"&&!lost){const response=await route.fetch();assert.equal(response.status(),201);lost++;await route.abort("failed");}else await route.continue();
   });
   await panel.getByRole("button",{name:"Создать",exact:true}).click();
   await panel.getByText("Точный слот уже существует в текущем расписании; исходный ответ не подтверждён.",{exact:true}).waitFor();
   assert.equal(lost,1);assert.ok(await exact(from));assert.equal(await publicAt(from),true);
   const item=panel.getByRole("listitem").filter({hasText:calendarDateLabel(from,zone)}).filter({has:page.getByRole("button",{name:"Изменить",exact:true})});
   await item.getByRole("button",{name:"Изменить",exact:true}).click();
   const next=new Date(Date.parse(from)+90*60000).toISOString();
   await panel.getByLabel("Начало",{exact:true}).fill(calendarLocalDateTime(next,zone).slice(0,16));
   await panel.getByLabel("Окончание",{exact:true}).fill(calendarLocalDateTime(endOf(next),zone).slice(0,16));
   const response=page.waitForResponse(r=>r.request().method()==="PATCH"&&r.url().includes("/v1/specialist/slots/"));
   await panel.getByRole("button",{name:"Сохранить",exact:true}).click();
   assert.equal((await response).status(),204);
   await panel.getByText("Новое время сохранено и проверено",{exact:true}).waitFor();
   assert.equal(await exact(from),null);assert.ok(await exact(next));assert.equal(await publicAt(next),true);
   const moved=panel.getByRole("listitem").filter({hasText:calendarDateLabel(next,zone)}).filter({has:page.getByRole("button",{name:"Удалить",exact:true})});
   page.once("dialog",dialog=>dialog.accept());
   await moved.getByRole("button",{name:"Удалить",exact:true}).click();
   await panel.getByText("Удаление проверено",{exact:true}).waitFor();
   assert.equal(await exact(next),null);assert.equal(await publicAt(next),false);
   await panel.getByRole("button",{name:"Добавить свободное время"}).click();
   await panel.getByRole("heading",{name:"Новое свободное время"}).waitFor();
   await setCookie(fixture.foreign);
   await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await panel.getByRole("heading",{name:"Новое свободное время"}).waitFor({state:"detached"});
   assert.equal(await panel.getByRole("button",{name:"Изменить",exact:true}).count(),0);
   console.log("REAL_SIGNED_WEB_SPECIALIST_CALENDAR_ZONE_OK",viewport.width);
  }finally{await context.close();}
 }
 }finally{await browser.close();}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true});}
