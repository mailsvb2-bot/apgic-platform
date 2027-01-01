import assert from "node:assert/strict";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {chromium} from "@playwright/test";
import {nativeScheduleRequest,nativeReadSchedulePolicy,nativeReadCalendarEntries} from "../../mobile/src/native-specialist-availability-client.ts";
import {readNativeSpecialistCalendarOwner,readNativeSpecialistCalendarWorkspace} from "../../mobile/src/native-specialist-workspace.ts";
import {calendarLocalISO,calendarLocalDateTime,calendarDateLabel,calendarExactRange,exactCurrentSlot,conditionalSchedulePolicyRequest,conditionalScheduleSlotRequest} from "../../../packages/contracts/src/specialist-calendar.ts";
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
const sendMutation=(m,selected=session,send=fetch)=>nativeScheduleRequest(selected,m.path,identity,current,{method:m.method,headers:{"Content-Type":"application/json"},body:JSON.stringify(m.body)},send);
assert.equal((await sendMutation(conditionalSchedulePolicyRequest(initialPolicy,nativePolicy))).status,204);
assert.equal((await sendMutation(conditionalSchedulePolicyRequest(initialPolicy,{...nativePolicy,max_meetings:99}))).status,409);
assert.equal((await nativeReadSchedulePolicy(session,identity,current)).max_meetings,7);
const nativeStart=new Date(fixture.nativeStart).toISOString(),create=conditionalScheduleSlotRequest(nativePolicy,fixture.offer,nativeStart,endOf(nativeStart));
let sent=0;
await assert.rejects(sendMutation(create,session,async(url,init)=>{
 const res=await fetch(url,init);assert.equal(res.status,201);sent++;throw Error("synthetic lost ACK");
}),/synthetic lost ACK/);
const slot=await exact(nativeStart);assert.ok(slot);assert.equal(sent,1);assert.equal(await publicAt(nativeStart),true);
assert.equal((await sendMutation(create)).status,409);
assert.equal((await exact(nativeStart)).slot_id,slot.slot_id);
const moved=new Date(Date.parse(nativeStart)+90*60000).toISOString();
assert.equal((await sendMutation(conditionalScheduleSlotRequest(nativePolicy,fixture.offer,moved,endOf(moved),slot))).status,204);
assert.equal(await exact(nativeStart),null);const movedSlot=await exact(moved);assert.ok(movedSlot);assert.equal(await publicAt(moved),true);
const removal=conditionalScheduleSlotRequest(nativePolicy,fixture.offer,moved,endOf(moved),movedSlot,true);
await assert.rejects(sendMutation(removal,{...session,sessionCookie:fixture.foreign}),/Сессия специалиста изменилась/);
assert.equal((await sendMutation(removal)).status,204);
assert.equal(await exact(moved),null);assert.equal(await publicAt(moved),false);
console.log("REAL_SIGNED_NATIVE_SPECIALIST_CALENDAR_OK");
const owned=await startOwnedNext({api,readyPath:"/",prefix:"apg-specialist-calendar-"});
const tlsBase=owned.tlsBase;
try{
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
   const previousPolicy=await nativeReadSchedulePolicy(session,identity,current),remotePolicy={...previousPolicy,max_meetings:newLimit+10};
   assert.equal((await sendMutation(conditionalSchedulePolicyRequest(previousPolicy,remotePolicy))).status,204);
   await panel.getByRole("button",{name:"Сохранить политику"}).click();
   await panel.getByText("Расписание изменилось или время больше недоступно. Обновите календарь.",{exact:true}).waitFor();
   assert.equal((await nativeReadSchedulePolicy(session,identity,current)).max_meetings,newLimit+10);
   await panel.getByLabel("Максимум встреч в день").fill(String(newLimit));
   await panel.getByRole("button",{name:"Сохранить политику"}).click();
   await panel.getByText("Политика сохранена и подтверждена сервером.",{exact:true}).waitFor();
   assert.equal((await nativeReadSchedulePolicy(session,identity,current)).max_meetings,newLimit);
   // An owner can lose both the conditional save response and its first signed readback.
   // The next action must verify the exact policy without issuing a second mutation.
   const pendingLimit=newLimit+1;
   await panel.getByLabel("Максимум встреч в день").fill(String(pendingLimit));
   let policyWrites=0, policyReads=0;
   await page.route("**/v1/specialist/schedule-policy/confirmed-owner",async route=>{
    const response=await route.fetch();assert.equal(response.status(),204);policyWrites++;await route.abort("failed");
   });
   await page.route("**/v1/specialist/schedule-policy",async route=>{
    if(route.request().method()==="GET"&&policyWrites===1&&++policyReads===1){const response=await route.fetch();assert.equal(response.status(),200);await route.abort("failed");}else await route.continue();
   });
   await panel.getByRole("button",{name:"Сохранить политику"}).click();
   await panel.getByRole("button",{name:"Проверить сохранённую политику"}).waitFor({timeout:5000});
   assert.equal((await nativeReadSchedulePolicy(session,identity,current)).max_meetings,pendingLimit);
   assert.equal(await panel.getByRole("button",{name:"Сохранить политику"}).isDisabled(),true);
   await panel.locator("#specialist-calendar-unverified-reason").waitFor();
   assert.equal(await panel.getByRole("button",{name:"Добавить свободное время"}).isDisabled(),true);
   await panel.getByRole("button",{name:"Проверить сохранённую политику"}).click();
   await panel.getByText("Точная политика уже действует; исходный ответ не подтверждён.",{exact:true}).waitFor();
   assert.equal(policyWrites,1);assert.equal(policyReads,2);
   assert.equal((await nativeReadSchedulePolicy(session,identity,current)).max_meetings,pendingLimit);
   await page.unroute("**/v1/specialist/schedule-policy/confirmed-owner");
   await page.unroute("**/v1/specialist/schedule-policy");
   console.log("REAL_SIGNED_WEB_SPECIALIST_POLICY_READBACK_OK",viewport.width);
   // Same-owner session restoration while a committed response is still in flight.
   // The old component cannot revive its stale form or issue a second PUT.
   const resumedLimit=pendingLimit+1;
   await panel.getByLabel("Максимум встреч в день").fill(String(resumedLimit));
   let resumedWrites=0,release,committed,finished;
   const waiting=new Promise(resolve=>{committed=resolve}),gate=new Promise(resolve=>{release=resolve}),done=new Promise(resolve=>{finished=resolve});
   await page.route("**/v1/specialist/schedule-policy/confirmed-owner",async route=>{
    try{const response=await route.fetch();assert.equal(response.status(),204);resumedWrites++;committed();await gate;await route.abort("failed");}finally{finished();}
   });
   try{
    await panel.getByRole("button",{name:"Сохранить политику"}).click();
    await Promise.race([waiting,new Promise((_,reject)=>setTimeout(()=>reject(Error("Policy PUT did not commit")),10000).unref())]);
    await panel.locator("#specialist-calendar-unverified-reason").waitFor();
    assert.equal(await panel.getByRole("button",{name:"Добавить свободное время"}).isDisabled(),true);
    await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
    await panel.getByLabel("Максимум встреч в день").waitFor({state:"detached"});
    await panel.getByRole("button",{name:"Настройки рабочего времени"}).waitFor();
   }finally{release();}
   await done;
   await page.unroute("**/v1/specialist/schedule-policy/confirmed-owner");
   await panel.getByRole("button",{name:"Настройки рабочего времени"}).click();
   await panel.getByLabel("Максимум встреч в день").waitFor();
   assert.equal(await panel.getByLabel("Максимум встреч в день").inputValue(),String(resumedLimit));
   assert.equal(await panel.getByRole("button",{name:"Проверить сохранённую политику"}).count(),0);
   assert.equal(await panel.getByRole("button",{name:"Сохранить политику"}).isEnabled(),true);
   assert.equal((await nativeReadSchedulePolicy(session,identity,current)).max_meetings,resumedLimit);
   assert.equal(resumedWrites,1);
   console.log("REAL_SIGNED_WEB_SPECIALIST_POLICY_SESSION_REFRESH_OK",viewport.width);
   await panel.getByRole("button",{name:"Добавить свободное время"}).click();
   const from=calendarLocalISO(local,zone), until=endOf(from);
   await panel.getByLabel("Услуга").selectOption(fixture.offer);
   await panel.getByLabel("Начало",{exact:true}).fill(local);
   await panel.getByLabel("Окончание",{exact:true}).fill(calendarLocalDateTime(until,zone).slice(0,16));
   let lost=0;
   await page.route("**/v1/specialist/offers/"+fixture.offer+"/slots/confirmed-owner",async(route)=>{
    if(route.request().method()==="POST"&&!lost){const response=await route.fetch();assert.equal(response.status(),201);lost++;await route.abort("failed");}else await route.continue();
   });
   await panel.getByRole("button",{name:"Создать",exact:true}).click();
   await panel.getByText("Точный слот уже существует в текущем расписании; исходный ответ не подтверждён.",{exact:true}).waitFor();
   assert.equal(lost,1);assert.ok(await exact(from));assert.equal(await publicAt(from),true);
   const item=panel.getByRole("listitem").filter({hasText:calendarDateLabel(from,zone)}).filter({has:page.getByRole("button",{name:"Изменить",exact:true})});
   await item.getByRole("button",{name:"Изменить",exact:true}).click();
   const before=await exact(from),activePolicy=await nativeReadSchedulePolicy(session,identity,current),longer=new Date(Date.parse(from)+50*60000).toISOString();
   assert.equal((await sendMutation(conditionalScheduleSlotRequest(activePolicy,fixture.offer,from,longer,before))).status,204);
   const recreated=exactCurrentSlot(await nativeRead(from),fixture.offer,from,longer);
   assert.ok(recreated);assert.equal(recreated.slot_id,before.slot_id);assert.notEqual(recreated.slot_created_at,before.slot_created_at);
   const attempted=new Date(Date.parse(from)+60*60000).toISOString();
   await panel.getByLabel("Начало",{exact:true}).fill(calendarLocalDateTime(attempted,zone).slice(0,16));
   await panel.getByLabel("Окончание",{exact:true}).fill(calendarLocalDateTime(endOf(attempted),zone).slice(0,16));
   await panel.getByRole("button",{name:"Сохранить",exact:true}).click();
   await panel.getByText("Расписание изменилось или время больше недоступно. Обновите календарь.",{exact:true}).waitFor();
   assert.equal((await nativeRead(from)).find(row=>row.slot_id===before.slot_id).slot_created_at,recreated.slot_created_at);
   assert.equal(await exact(attempted),null);
   const blocked=panel.getByRole("button",{name:"Добавить свободное время"});
   assert.equal(await blocked.isDisabled(),true);
   const unavailable=panel.locator("#specialist-calendar-unverified-reason");
   assert.equal(await unavailable.isVisible(),true);
   assert.equal(await unavailable.innerText(),"Расписание не подтверждено. Нажмите «Обновить», чтобы снова открыть изменение свободного времени.");
   assert.equal(await blocked.getAttribute("aria-describedby"),await unavailable.getAttribute("id"));
   await panel.getByRole("button",{name:"Обновить",exact:true}).click();
   await item.getByRole("button",{name:"Изменить",exact:true}).click();
   assert.equal(await unavailable.count(),0);
   const next=new Date(Date.parse(from)+90*60000).toISOString();
   await panel.getByLabel("Начало",{exact:true}).fill(calendarLocalDateTime(next,zone).slice(0,16));
   await panel.getByLabel("Окончание",{exact:true}).fill(calendarLocalDateTime(endOf(next),zone).slice(0,16));
   const response=page.waitForResponse(r=>r.request().method()==="POST"&&r.url().includes("/change-unused"));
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
}finally{await owned.close();}
