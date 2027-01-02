import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {runNativeBookingCalendarEmulation} from "./native-purchase-foreground/run.mjs";
import {readNativeSpecialistWorkspace,inspectNativeSpecialistConsultation} from "../../mobile/src/native-specialist-workspace.ts";
import {readReschedules,rescheduleKey,proposeReschedule,decideReschedule} from "../../mobile/src/booking-reschedule-client.ts";
import {absoluteRescheduleDraft,relativeRescheduleDraft} from "../../../packages/contracts/src/booking-reschedule-request.ts";
import {readBookingReportJourney} from "../../../packages/contracts/src/booking-service-report.ts";
import {openNativeBookingCalendar} from "../../mobile/src/native-booking-calendar.ts";
import {readPersonalBookingScope,readPersonalSessionJSON} from "../../mobile/src/client-personal-session.ts";
import {specialistWorkspaceGroups,localSpecialistMonth,specialistConsultationMayEnter} from "../../../packages/contracts/src/specialist-workspace.ts";
import {privateCalendarSnapshotValid} from "../../../packages/contracts/src/booking-calendar-export.ts";
const api=process.env.APGIC_SPECIALIST_WORKSPACE_ORIGIN, f=JSON.parse(process.env.APGIC_SPECIALIST_WORKSPACE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const month=localSpecialistMonth(new Date(f.start)),session={baseURL:api,sessionCookie:f.seller};
const native=await readNativeSpecialistWorkspace(session,month,()=>true,f.sellerID);
const row=native.entries.find(e=>e.booking_id===f.booking);assert.ok(row);assert.equal(Date.parse(row.starts_at),Date.parse(f.start));
const groups=specialistWorkspaceGroups(native.entries);
if(f.state==="confirmed"){
 assert.ok(groups.upcoming.some(x=>x.booking_id===f.booking));assert.equal(specialistConsultationMayEnter(row),true);
 const ready=await inspectNativeSpecialistConsultation(session,month,f.booking,f.sellerID,()=>true);assert.equal(ready.readiness.role,"SPECIALIST");
 const reschedules=await readReschedules(session,f.booking,()=>true);assert.equal(Date.parse(reschedules.booking.starts_at),Date.parse(f.start));
 const cal=await fetch(api+"/v1/bookings/"+f.booking+"/calendar.ics",{headers:{Cookie:f.seller}});assert.equal(cal.status,200);assert.equal(privateCalendarSnapshotValid(await cal.text(),"booking"),true);
 const selectedBooking=reschedules.booking,clientCalendarSession={baseURL:api,sessionCookie:f.client};
 const clientIdentity=(await readPersonalBookingScope(clientCalendarSession,()=>true)).identity_id;
 for(const [participant,identity] of [[session,f.sellerID],[clientCalendarSession,clientIdentity]]){
  let opens=0;
  const open=async url=>{assert.equal(url,"https://apgic.ru/bookings/"+f.booking+"/calendar");opens++};
  assert.equal(await openNativeBookingCalendar(participant,selectedBooking,identity,()=>true,open),true);
  assert.equal(opens,1);
  await assert.rejects(openNativeBookingCalendar(participant,selectedBooking,identity,()=>true,open,async(url,init)=>{
   const response=await fetch(url,init);
   if(new URL(String(url)).pathname.endsWith("/calendar.ics")&&response.ok){
    return new Response((await response.text()).replace("SUMMARY:Встреча","SUMMARY:Недопустимый текст"),{headers:{"Content-Type":"text/calendar"}});
   }
   return response;
  }));assert.equal(opens,1);
  await assert.rejects(openNativeBookingCalendar(participant,selectedBooking,identity,()=>true,open,async(url,init)=>{
   const headers=new Headers(init?.headers);if(new URL(String(url)).pathname.endsWith("/calendar.ics"))headers.set("Cookie",participant===session?f.client:f.seller);
   return fetch(url,{...init,headers});
  }));assert.equal(opens,1);
 }
 console.log("REAL_SIGNED_NATIVE_BOOKING_CALENDAR_OWNER_OK");

 // Real existing native proposal owner -> other signed participant approves.
 const draft=relativeRescheduleDraft(reschedules.booking,"later","0","0","1"),next=draft.proposed_start;
 const key=await rescheduleKey(session,f.booking,()=>true),proposal=await proposeReschedule(session,f.booking,key,draft,()=>true);
 const clientSession={baseURL:api,sessionCookie:f.client},incoming=(await readReschedules(clientSession,f.booking,()=>true)).requests.find(q=>q.id===proposal.id);
 assert.ok(incoming&&!incoming.mine);await decideReschedule(clientSession,f.booking,incoming,"ACCEPTED",()=>true);
 const moved=await inspectNativeSpecialistConsultation(session,month,f.booking,f.sellerID,()=>true);
 assert.equal(Date.parse(moved.view.entries.find(e=>e.booking_id===f.booking).starts_at),Date.parse(next));
 const after=await fetch(api+"/v1/bookings/"+f.booking+"/calendar.ics",{headers:{Cookie:f.seller}});assert.equal(after.status,200);
 const snapshot=await after.text();assert.equal(privateCalendarSnapshotValid(snapshot,"booking"),true);
 assert.ok(snapshot.includes("DTSTART:"+next.replace(/[-:]/g,"").replace(/\.\d{3}Z$/,"Z")));f.start=next;
 console.log("REAL_SIGNED_NATIVE_SPECIALIST_RESCHEDULE_AND_CALENDAR_OK");
}else{
 assert.ok(groups.history.some(x=>x.booking_id===f.booking));assert.equal(specialistConsultationMayEnter(row),false);
 if(f.state==="technical"){
  const ready=await inspectNativeSpecialistConsultation(session,month,f.booking,f.sellerID,()=>true);assert.equal(ready.readiness.consultation_state,"TECHNICAL_FAILURE");
  const report=await readBookingReportJourney(f.booking,undefined,(path,init)=>readPersonalSessionJSON(session,path,init??{},()=>true),f.sellerID,"SPECIALIST");
  assert.equal(report.technical_failure_eligible,true);
 }else await assert.rejects(inspectNativeSpecialistConsultation(session,month,f.booking,f.sellerID,()=>true));
}
await assert.rejects(readNativeSpecialistWorkspace({baseURL:api,sessionCookie:f.foreign},month,()=>true,f.sellerID));
let changed=false;
await assert.rejects(readNativeSpecialistWorkspace(session,month,()=>true,f.sellerID,async(url,init)=>{
 if(new URL(String(url)).pathname==="/v1/specialist/workspace"){changed=true;}
 const headers=new Headers(init?.headers);if(changed&&new URL(String(url)).pathname==="/v1/mobile/workspaces")headers.set("Cookie",f.client);
 return fetch(url,{...init,headers});
}));
console.log("REAL_SIGNED_NATIVE_SPECIALIST_WORKSPACE_OK",f.state);
const web=await startOwnedNext({api,readyPath:"/",prefix:"apg-specialist-workspace-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(f.seller);const page=await context.newPage();
   if(f.state==="confirmed"){
    const calendarPath="/v1/bookings/"+f.booking+"/calendar.ics";
    await page.goto(tlsBase+"/bookings/"+f.booking+"/calendar");
    const button=page.getByRole("button",{name:"Скачать актуальный файл .ics"});
    const receipt=page.waitForResponse(r=>r.url().endsWith(calendarPath));
    const download=page.waitForEvent("download");await button.click();
    const response=await receipt;assert.equal(response.status(),200);assert.equal(response.request().headers()["x-client-personal-identity"],f.sellerID);
    const file=await download;assert.equal(file.suggestedFilename(),"apgic-appointment.ics");
    assert.equal(privateCalendarSnapshotValid(readFileSync(await file.path(),"utf8"),"booking"),true);
    let unexpected=0;page.on("download",()=>unexpected++);
    await page.route("**"+calendarPath,async route=>{
     const actual=await route.fetch();assert.equal(actual.status(),200);
     await route.fulfill({response:actual,body:(await actual.text()).replace("CLASS:PRIVATE\r\n","")});
    });
    await button.click();await page.getByText("Сервер не подтвердил файл календаря.",{exact:true}).waitFor();
    await page.unroute("**"+calendarPath);
    await page.route("**"+calendarPath,async route=>{
     const actual=await route.fetch();assert.equal(actual.status(),200);await setCookie(f.client);await route.fulfill({response:actual});
    });
    await button.click();await page.getByText("Сессия изменилась. Войдите в APGIC и проверьте запись заново.",{exact:true}).waitFor();
    await page.unroute("**"+calendarPath);assert.equal(unexpected,0);await setCookie(f.seller);
    console.log("REAL_SIGNED_BOOKING_CALENDAR_OWNER_AND_SCHEMA_OK",viewport.width);
   }
   await page.goto(tlsBase+"/specialist");
   await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Расписание"}).click();
   const panel=page.getByRole("region",{name:"Календарь и записи специалиста"});
   await panel.getByLabel("Месяц").fill(month);
   const name=f.state==="confirmed"?"Открыть консультацию":f.state==="technical"?"Проверить состояние":null;
   if(name){
    const exact=panel.locator('a[href="/specialist/consultations/'+f.booking+'"]');await exact.waitFor();assert.equal(await exact.count(),1);
    await exact.click();await page.getByRole("region",{name:"Готовность участников и личный отклик"}).waitFor();
    if(f.state==="technical"){
     await page.getByText("Медиасервис подтвердил технический сбой.",{exact:false}).waitFor();await page.getByRole("region",{name:"Обращение по записи"}).getByRole("button",{name:"Проверить обращения"}).click();await page.getByRole("region",{name:"Обращение по записи"}).getByLabel("Тип обращения").waitFor();
    }
    await page.goto(tlsBase+"/specialist");await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Расписание"}).click();await panel.getByLabel("Месяц").fill(month);await panel.locator('a[href="/specialist/consultations/'+f.booking+'"]').waitFor();
    if(f.state==="confirmed"){
     const clientSession={baseURL:api,sessionCookie:f.client};
     const localMinute=value=>{const d=new Date(value);return new Date(d.getTime()-d.getTimezoneOffset()*60000).toISOString().slice(0,16);};
     const openProposal=async item=>{
      // A fresh account view is asynchronous; wait for its exact booking
      // control, not a synchronous count before the owned item is loaded.
      await item.getByRole("button",{name:/^(Перенести консультацию \/ предложения|Скрыть предложения)/}).waitFor();
      const toggle=item.getByRole("button",{name:/^Перенести консультацию \/ предложения/});
      if(await toggle.count())await toggle.click();
      await item.getByLabel(/Новая дата и время/).waitFor();
      await item.getByRole("button",{name:/^Обновить предложения/}).click();
     };
     const proposalMove=async(item,direction,proposer,approver,absolute=false)=>{
      const before=(await readReschedules(proposer,f.booking,()=>true)).booking;
      const target=new Date(Date.parse(before.starts_at)+(direction==="earlier"?-60000:60000));
      const expected=absolute?absoluteRescheduleDraft(before,localMinute(target)):relativeRescheduleDraft(before,direction,"0","0","1");
      await openProposal(item);
      if(absolute){await item.getByLabel(/Новая дата и время/).fill(localMinute(target));}
      else {await item.getByLabel(/Направление переноса/).selectOption(direction);
       await item.getByLabel(/Минут переноса/).fill("1");
       await item.getByRole("button",{name:/^Рассчитать новую дату/}).click();
      }
      const response=page.waitForResponse(r=>r.request().method()==="POST"&&r.url().endsWith("/reschedule-requests"));
      await item.getByRole("button",{name:absolute?/^Предложить перенос/:/^Предложить рассчитанный перенос/}).click();
      const receipt=await response;assert.equal(receipt.status(),201);assert.deepEqual(receipt.request().postDataJSON(),expected);
      const created=await receipt.json(),pending=await readReschedules(approver,f.booking,()=>true);
      assert.equal(Date.parse(pending.booking.starts_at),Date.parse(before.starts_at));
      const incoming=pending.requests.find(q=>q.id===created.id);assert.ok(incoming&&!incoming.mine);
      await decideReschedule(approver,f.booking,incoming,"ACCEPTED",()=>true);
      assert.equal(Date.parse((await readReschedules(proposer,f.booking,()=>true)).booking.starts_at),Date.parse(expected.proposed_start));
     };
     const specialistItem=panel.locator("li").filter({has:page.locator('a[href="/specialist/consultations/'+f.booking+'"]')});
     const before=(await readReschedules(session,f.booking,()=>true)).booking;
     await openProposal(specialistItem);
     const staleTarget=localMinute(new Date(Date.parse(before.starts_at)+2*60000));
     await specialistItem.getByLabel(/Новая дата и время/).fill(staleTarget);
     const competing=relativeRescheduleDraft(before,"later","0","0","1");
     const competingKey=await rescheduleKey(clientSession,f.booking,()=>true);
     const competingRow=await proposeReschedule(clientSession,f.booking,competingKey,competing,()=>true);
     const competingIncoming=(await readReschedules(session,f.booking,()=>true)).requests.find(q=>q.id===competingRow.id);
     assert.ok(competingIncoming&&!competingIncoming.mine);
     await decideReschedule(session,f.booking,competingIncoming,"ACCEPTED",()=>true);
     const settled=await readReschedules(session,f.booking,()=>true);
     const staleResponse=page.waitForResponse(r=>r.request().method()==="POST"&&r.url().endsWith("/reschedule-requests"));
     await specialistItem.getByRole("button",{name:/^Предложить перенос/}).click();
     const staleReceipt=await staleResponse;
     assert.equal(staleReceipt.status(),409);assert.deepEqual(staleReceipt.request().postDataJSON(),absoluteRescheduleDraft(before,staleTarget));
     const unchanged=await readReschedules(session,f.booking,()=>true);
     assert.equal(unchanged.booking.starts_at,settled.booking.starts_at);
     assert.deepEqual(unchanged.requests.map(q=>q.id),settled.requests.map(q=>q.id));
     await specialistItem.getByRole("button",{name:/^Обновить предложения/}).click();
     await page.getByText("Исходное время записи изменилось. Введите новую дату заново.",{exact:true}).waitFor();
     assert.equal(await specialistItem.getByLabel(/Новая дата и время/).inputValue(),"");
     await proposalMove(specialistItem,"earlier",session,clientSession,true);
     assert.equal(Date.parse((await readReschedules(session,f.booking,()=>true)).booking.starts_at),Date.parse(f.start));
     await proposalMove(specialistItem,"earlier",session,clientSession);
     await context.clearCookies();await setCookie(f.client);await page.goto(tlsBase+"/personal");
     const clientItem=page.locator("li.personal-booking").filter({has:page.locator('a[href="/bookings/'+f.booking+'"]')});
     await proposalMove(clientItem,"later",clientSession,session,true);
     await proposalMove(clientItem,"later",clientSession,session);
     await proposalMove(clientItem,"earlier",clientSession,session,true);
     assert.equal(Date.parse((await readReschedules(session,f.booking,()=>true)).booking.starts_at),Date.parse(f.start));
     console.log("REAL_SIGNED_WEB_BOTH_PARTICIPANTS_ANCHORED_ABSOLUTE_RELATIVE_AND_STALE_REJECTION_OK",viewport.width);
     await context.clearCookies();await setCookie(f.seller);await page.goto(tlsBase+"/specialist");await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Расписание"}).click();await panel.getByLabel("Месяц").fill(month);await panel.locator('a[href="/specialist/consultations/'+f.booking+'"]').waitFor();
    }
   }else{
    await panel.getByText("Запись отменена",{exact:false}).waitFor();assert.equal(await panel.locator('a[href="/specialist/consultations/'+f.booking+'"]').count(),0);
   }
   await context.clearCookies();await setCookie(f.client);
   await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await panel.getByRole("heading",{name:"Предстоящие записи (0)"}).waitFor();
   assert.equal(await panel.locator('a[href="/specialist/consultations/'+f.booking+'"]').count(),0);
   assert.equal(await panel.getByText("Запись отменена",{exact:false}).count(),0);
   console.log("REAL_SIGNED_WEB_SPECIALIST_WORKSPACE_OK",f.state,viewport.width);
  }finally{await context.close()}
 }if(f.state==="confirmed")await runNativeBookingCalendarEmulation(browser);
 }finally{await browser.close()}
}finally{await web.close();}
