// Optional local end-to-end harness for the isolated signed PostgreSQL fixture.
// Invoked only by TestVerifiedLiveEventCaptureAndLateRefundPostgres with explicit
// APGIC_RUN_LIVE_PURCHASE_BROWSER=1, never against a deployed API.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {openNativeFreeEvent,readNativeFreeEventGrant,readNativeLiveRegistration} from "../../mobile/src/native-live-registration-client.ts";
import {openNativeLiveCalendar} from "../../mobile/src/native-live-calendar.ts";
import {privateCalendarSnapshotValid} from "../../../packages/contracts/src/booking-calendar-export.ts";
import {readNativeLiveSeat,nativeLiveSeatKey} from "../../mobile/src/native-live-seat-client.ts";
import {livePurchaseLines} from "../../../packages/contracts/src/live-event-purchase-history.ts";
import {readNativeLivePurchaseDetail} from "../../mobile/src/native-live-purchase-detail.ts";
import {readNativeEntitlementHistory} from "../../mobile/src/native-purchased-entitlements.ts";
const api=process.env.APGIC_LIVE_HISTORY_TEST_ORIGIN;
const buyers=JSON.parse(process.env.APGIC_LIVE_HISTORY_TEST_BUYERS||"[]");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const organizer=JSON.parse(process.env.APGIC_LIVE_ORGANIZER_CANCEL_TEST||"null");
if(!organizer)assert.equal(buyers.length,3);
const port=43365,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43366";
const temp=mkdtempSync(join(tmpdir(),"apg-live-history-tls-"));
const cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{
 const upstream=request(base+req.url,{method:req.method,headers:req.headers},result=>{res.writeHead(result.statusCode??502,result.headers);result.pipe(res)});
 upstream.on("error",()=>{res.writeHead(502);res.end()});req.pipe(upstream);
});
await new Promise(resolve=>proxy.listen(43366,"127.0.0.1",resolve));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try {
 let ready=false;
 for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready,"Next production application did not start");
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 const calendarDownload=async(page,eventID)=>{
  await page.getByRole("link",{name:"Экспорт в календарь (.ics)"}).click();await page.getByRole("heading",{name:"Экспорт мероприятия в календарь"}).waitFor();
  const pending=page.waitForEvent("download");await page.getByRole("button",{name:"Скачать актуальный файл .ics"}).click();const download=await pending;
  assert.equal(download.suggestedFilename(),"apgic-event.ics");const body=readFileSync(await download.path(),"utf8");assert.equal(privateCalendarSnapshotValid(body,"live-event"),true);assert.ok(!body.includes(eventID));
 };
 if(organizer){
  const {event,owner,mode}=organizer;
  const open=async(cookie,viewport)=>{const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);return context};
  if(mode==="free-history"){
   const buyer=buyers[0],native=await readNativeEntitlementHistory({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,"free-live-event-registrations","",()=>true);
   assert.equal(native.kind,"free-live-event-registrations");assert.equal(native.page.items.length,2);
   const active=native.page.items.find(i=>i.event_id===event);assert.equal(active.registration_state,"REGISTERED");assert.equal(active.id,organizer.registration);assert.equal(active.attendance,"MEDIA_CONFIRMED");
   assert.equal((await readNativeLiveRegistration({baseURL:api,sessionCookie:buyer.cookie},event,()=>true)).attendance,"MEDIA_CONFIRMED");
   const cancelled=native.page.items.find(i=>i.event_id===organizer.cancelled_event);assert.equal(cancelled.event_state,"CANCELLED");
   const grant=await readNativeFreeEventGrant({baseURL:api,sessionCookie:buyer.cookie},event,active.id,buyer.identity,()=>true);
   assert.equal(grant.join_url,"https://join.invalid/room#ucr_join=synthetic-local-grant");
   let opened="";
   assert.equal(await openNativeFreeEvent({baseURL:api,sessionCookie:buyer.cookie},event,active.id,buyer.identity,()=>true,async uri=>{opened=uri}),true);
   assert.equal(opened,"https://join.invalid/room#ucr_join=synthetic-local-grant");
   assert.equal(await openNativeFreeEvent({baseURL:api,sessionCookie:buyer.cookie},event,active.id,buyer.identity,()=>false,async()=>assert.fail("inactive native must not open")).catch(()=>false),false);
   let scopeCurrent=true,nativeHandoffs=0;
   await assert.rejects(openNativeFreeEvent({baseURL:api,sessionCookie:buyer.cookie},event,active.id,buyer.identity,()=>scopeCurrent,async()=>{nativeHandoffs++},async(url,init)=>{
    const reply=await fetch(url,init);if(String(url).endsWith("/join"))scopeCurrent=false;return reply;
   }));assert.equal(nativeHandoffs,0);
   let calendarURL="";assert.equal(await openNativeLiveCalendar({baseURL:api,sessionCookie:buyer.cookie},event,buyer.identity,false,active.id,()=>true,async uri=>{calendarURL=uri}),true);
   assert.equal(calendarURL,"https://apgic.ru/live-events/"+event+"/calendar");
   await assert.rejects(openNativeLiveCalendar({baseURL:api,sessionCookie:buyer.cookie},organizer.cancelled_event,buyer.identity,false,cancelled.id,()=>true,async()=>assert.fail("cancelled calendar opened")));
   console.log("REAL_NATIVE_FREE_CALENDAR_OK");
   console.log("REAL_NATIVE_FREE_HISTORY_AND_CATALOG_HANDOFF_OK");
   for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
    const context=await open(buyer.cookie,viewport);try{
     const page=await context.newPage();await page.goto(tlsBase+"/personal");
     const panel=page.getByRole("region",{name:"Мои бесплатные мероприятия"});await panel.getByRole("button",{name:"Проверить мероприятия"}).click();
     const activeLink=panel.locator('a[href="/live-events/'+event+'"]');await activeLink.waitFor();
     await panel.getByText("Участие подтверждено медиасервисом. Продолжительность и завершение не подтверждены.",{exact:true}).waitFor();
     await panel.getByText("Мероприятие отменено. Доступ закрыт.",{exact:true}).waitFor();
     await activeLink.click();await page.getByText("Вы зарегистрированы.",{exact:true}).waitFor();
     await page.getByText("Участие подтверждено медиасервисом. Продолжительность и завершение не подтверждены.",{exact:true}).waitFor();
     await calendarDownload(page,event);await page.goto(tlsBase+"/live-events/"+event);await page.getByText("Вы зарегистрированы.",{exact:true}).waitFor();
     // Intercept the exact synthetic join origin locally. No external traffic or
     // real provider credentials; the browser performs the actual navigation.
     let handoffs=0;
     await context.route("https://join.invalid/**",async route=>{handoffs++;assert.equal(route.request().headers().referer,undefined);await route.fulfill({status:200,contentType:"text/html",body:"<h1>Synthetic local group entry</h1>"});});
     await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).click();
     await page.getByRole("heading",{name:"Synthetic local group entry"}).waitFor();
     assert.equal(page.url(),"https://join.invalid/room#ucr_join=synthetic-local-grant");assert.equal(handoffs,1);
     // No network access to the synthetic provider origin.
     await page.goto(tlsBase+"/personal");await panel.getByRole("button",{name:"Проверить мероприятия"}).click();
     await panel.locator('a[href="/live-events/'+organizer.cancelled_event+'"]').click();
     await page.getByText("Мероприятие отменено. Доступ к эфиру закрыт.",{exact:true}).waitFor();
     assert.equal(await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),0);
     assert.equal(await page.getByRole("link",{name:"Экспорт в календарь (.ics)"}).count(),0);
     // During an actual signed ICS response, switch account before the client
     // can produce a file, then verify the signed foreign account cannot get it.
     await page.goto(tlsBase+"/live-events/"+event+"/calendar");let downloads=0;page.on("download",()=>downloads++);
     let resolveCalendarSwitch;const switchedCalendar=new Promise(resolve=>{resolveCalendarSwitch=resolve});
     await page.route("**/v1/live-events/"+event+"/calendar.ics",async route=>{
      const response=await route.fetch();assert.equal(response.status(),200);const value=organizer.foreign_cookie,split=value.indexOf("=");
      await context.clearCookies();await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
      await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await route.fulfill({response}).catch(()=>{});resolveCalendarSwitch();
     });
     await page.getByRole("button",{name:"Скачать актуальный файл .ics"}).click();await switchedCalendar;await page.waitForFunction(()=>!document.querySelector("main button")?.disabled);
     await page.unroute("**/v1/live-events/"+event+"/calendar.ics");await page.getByRole("button",{name:"Скачать актуальный файл .ics"}).click();
     await page.getByText("Подтверждённое участие недоступно вашему аккаунту.",{exact:true}).waitFor();assert.equal(downloads,0);
     const value=buyer.cookie,split=value.indexOf("=");await context.clearCookies();await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
     console.log("REAL_WEB_FREE_CALENDAR_AND_SWITCH_OK",viewport.width);
     // Re-open with the original signed buyer and switch the signed session
     // while the actual provider response is in flight. No grant may escape.
     await page.goto(tlsBase+"/live-events/"+event);await page.getByText("Вы зарегистрированы.",{exact:true}).waitFor();
     let switched=false;
     await page.route("**/v1/live-events/"+event+"/join",async route=>{
      const response=await route.fetch();assert.equal(response.status(),200);
      const value=organizer.foreign_cookie,split=value.indexOf("=");
      await context.clearCookies();await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
      await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));switched=true;
      await route.fulfill({response});
     });
     await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).click();
     await page.getByRole("button",{name:"Зарегистрироваться бесплатно"}).waitFor();
     assert.equal(switched,true);assert.equal(await page.getByText("Участие подтверждено медиасервисом. Продолжительность и завершение не подтверждены.",{exact:true}).count(),0);assert.equal(handoffs,1);assert.equal(page.url(),tlsBase+"/live-events/"+event);
     console.log("REAL_WEB_FREE_HISTORY_AND_GRANT_OK",viewport.width);
    }finally{await context.close()}
   }
  }else if(mode==="free-cancelled"){
   const buyer=buyers[0],native=await readNativeLiveRegistration({baseURL:api,sessionCookie:buyer.cookie},event,()=>true);
   assert.equal(native.event_state,"CANCELLED");assert.deepEqual(native.notices.map(n=>n.purpose),["LIVE_EVENT_CANCELLED"]);assert.equal(native.notices[0].state,"TRANSPORT_NOT_CONFIGURED");
   console.log("REAL_NATIVE_FREE_EVENT_CANCEL_NOTICE_OK");
   for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
    const context=await open(buyer.cookie,viewport);try{
     const page=await context.newPage();await page.goto(tlsBase+"/live-events/"+event);
     await page.getByText("Мероприятие отменено. Доступ к эфиру закрыт.",{exact:true}).waitFor();
     await page.getByRole("region",{name:"Уведомления о мероприятии"}).getByText("Уведомление об отмене мероприятия создано. Внешняя доставка не настроена.").waitFor();
     assert.equal(await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),0);
     console.log("REAL_WEB_FREE_EVENT_CANCEL_NOTICE_OK",viewport.width);
    }finally{await context.close()}
   }
  }else{
  if(mode==="cancel"){
   const context=await open(owner.cookie,{width:1440,height:900});
   try{
    const page=await context.newPage();await page.goto(tlsBase+"/organization/live-events");
    const card=page.locator("li.live-event-card").filter({has:page.locator('a[href="/live-events/'+event+'"]')});
    await card.getByText("При отмене будут запрошены полные возвраты по исходным платежам.",{exact:false}).waitFor();
    await card.getByRole("button",{name:"Отменить мероприятие"}).click();
    await card.getByText("Возвраты: запрошено 2; требуют банковского подтверждения 0; подтверждено 0.").waitFor();
    await page.reload();await card.getByText("Возвраты: запрошено 2; требуют банковского подтверждения 0; подтверждено 0.").waitFor();
    console.log("REAL_WEB_ORGANIZER_CANCEL_OK");
   }finally{await context.close()}
  }
  for(const buyer of buyers){
   const native=await readNativeEntitlementHistory({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,"live-event-purchases","",()=>true);
   const item=native.page.items.find(x=>x.event_id===event);assert.ok(item);
   assert.equal(item.event_state,"CANCELLED");assert.equal(item.payment_verified,false);
   assert.equal(item.refund_status,mode==="cancel"?"REQUESTED":"SUCCEEDED");
   assert.equal(item.registration_state,mode==="cancel"?"REGISTERED":"CANCELLED");
   assert.ok(livePurchaseLines(item).join(" ").includes(mode==="cancel"?"Доступ закрыт":"подтверждённого возврата"));
   assert.deepEqual(item.notices.map(n=>n.purpose).sort(),["LIVE_EVENT_CANCELLED",mode==="cancel"?"LIVE_EVENT_REFUND_REQUESTED":"LIVE_EVENT_REFUND_CONFIRMED"].sort());
   assert.ok(item.notices.every(n=>n.state==="TRANSPORT_NOT_CONFIGURED"));
   const exact=await readNativeLivePurchaseDetail({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,item.id,()=>true);
   assert.equal(exact.current_reservation,true);assert.equal(exact.captured_amount_minor,item.price_minor);assert.equal(exact.refund_verified_minor,mode==="cancel"?undefined:item.price_minor);
   console.log("REAL_NATIVE_ORGANIZER_REFUND_OK",mode);
   for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
    const context=await open(buyer.cookie,viewport);
    try{
     const page=await context.newPage();await page.goto(tlsBase+"/personal");
     const panel=page.getByRole("region",{name:"Мои платные мероприятия"});
     await panel.getByRole("button",{name:"Проверить мероприятия"}).click();
     await panel.getByText(mode==="cancel"?"Мероприятие отменено. Доступ закрыт. Регистрация ожидает подтверждённого возврата.":"Регистрация отменена после подтверждённого возврата.").waitFor();
     await panel.getByText("Уведомление об отмене мероприятия создано. Внешняя доставка не настроена.",{exact:true}).waitFor();
     await panel.getByText(mode==="cancel"?"Уведомление о запросе возврата создано. Внешняя доставка не настроена.":"Уведомление о подтверждённом возврате создано. Внешняя доставка не настроена.",{exact:true}).waitFor();
     assert.equal(await panel.getByRole("link",{name:"Открыть исходный резерв"}).count(),0);
     await panel.getByRole("link",{name:"Проверить исходный резерв и возврат"}).click();
     await page.getByText("Исходный резерв: "+item.id,{exact:true}).waitFor();
     await page.getByRole("button",{name:"Открыть карточку текущего мероприятия"}).click();
     await page.getByText("Мероприятие отменено. Доступ к эфиру закрыт.",{exact:true}).waitFor();
     await page.getByText(mode==="cancel"?"Полный возврат запрошен; банковское исполнение не подтверждено.":"Возврат подтверждён банком.",{exact:true}).waitFor();
     assert.equal(await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),0);
     console.log("REAL_WEB_ORGANIZER_REFUND_OK",mode,viewport.width);
    }finally{await context.close()}
   }
  }
  }
 }else{
 for(const [index,buyer] of buyers.entries()){
   const native=await readNativeEntitlementHistory({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,"live-event-purchases","",()=>true);
   assert.equal(native.kind,"live-event-purchases");
   assert.equal(native.page.identity_id,buyer.identity);
   const item=native.page.items.find(x=>x.id===buyer.hold);
   if(index===0){assert.equal(item?.payment_verified,true);assert.equal(item?.registration_state,"REGISTERED");assert.equal(item?.price_minor,52000);assert.equal(item.notices[0].purpose,"LIVE_EVENT_REGISTERED");assert.equal(item.notices[0].state,"TRANSPORT_NOT_CONFIGURED")}
   if(index===1){assert.equal(item?.refund_status,"SUCCEEDED");assert.equal(item?.payment_verified,false);assert.equal(item.notices[0].purpose,"LIVE_EVENT_REFUND_CONFIRMED");assert.equal(item.notices[0].state,"TRANSPORT_NOT_CONFIGURED")}
   if(index<2){const detail=await readNativeLivePurchaseDetail({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,buyer.hold,()=>true);assert.equal(detail.item.id,buyer.hold);assert.equal(detail.captured_amount_minor,52000);assert.equal(detail.current_reservation,index===0);assert.equal(detail.refund_verified_minor,index===1?52000:undefined);}
   if(index===2){assert.equal(native.page.items.length,0);await assert.rejects(readNativeLivePurchaseDetail({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,buyers[0].hold,()=>true));}
   if(index===0){let uri="";assert.equal(await openNativeLiveCalendar({baseURL:api,sessionCookie:buyer.cookie},buyer.event,buyer.identity,true,undefined,()=>true,async value=>{uri=value}),true);assert.equal(uri,"https://apgic.ru/live-events/"+buyer.event+"/calendar");console.log("REAL_NATIVE_PAID_CALENDAR_OK");}
   if(index===1)await assert.rejects(openNativeLiveCalendar({baseURL:api,sessionCookie:buyer.cookie},buyer.event,buyer.identity,true,undefined,()=>true,async()=>assert.fail("refund calendar opened")));

   for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
     const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
     try{
       const split=buyer.cookie.indexOf("=");
       await context.addCookies([{name:buyer.cookie.slice(0,split),value:buyer.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
       const page=await context.newPage();
       await page.goto(tlsBase+"/personal");
       const panel=page.getByRole("region",{name:"Мои платные мероприятия"});
       await panel.getByRole("button",{name:"Проверить мероприятия"}).click();
       if(index===0){
        await panel.getByText("Подтверждена оплата и регистрация. Возможность входа проверяется отдельно.").waitFor();
        await panel.getByText("Уведомление о регистрации создано. Внешняя доставка не настроена.").waitFor();
        const link=panel.getByRole("link",{name:"Открыть исходный резерв"}).first();
        assert.equal(await link.getAttribute("href"),"/live-events/purchases/"+buyer.hold);
        await link.click();
        await page.getByText("Исходный резерв: "+buyer.hold,{exact:true}).waitFor();
        await page.getByText("Фискальный чек не подтверждён.",{exact:true}).waitFor();
        await page.getByRole("button",{name:"Открыть карточку текущего мероприятия"}).click();
        await page.getByText("Подтверждена оплата и регистрация.",{exact:true}).waitFor();
        assert.equal(await page.getByRole("button",{name:"Отменить регистрацию"}).count(),0);
        assert.equal(await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),0);
        await page.getByText("Платный вход в эфир пока не настроен. Оплата и регистрация не являются медиадоступом.",{exact:true}).waitFor();
        await calendarDownload(page,buyer.event);console.log("REAL_WEB_PAID_CALENDAR_OK",viewport.width);
       }
       if(index===1){
        await panel.getByText("Возврат подтверждён банком.").waitFor();
        assert.equal(await panel.getByRole("link",{name:"Экспорт в календарь (.ics)"}).count(),0);
        await panel.getByRole("link",{name:"Проверить исходный резерв и возврат"}).click();
        await page.getByText("Исходный резерв: "+buyer.hold,{exact:true}).waitFor();
        await page.getByText("Это предыдущий резерв; более новый резерв не заменяет эту запись.",{exact:true}).waitFor();
        const foreign=buyers[2].cookie,splitForeign=foreign.indexOf("=");
        await context.addCookies([{name:foreign.slice(0,splitForeign),value:foreign.slice(splitForeign+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
        await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
        await page.getByRole("alert").filter({hasText:"Не удалось подтвердить исходный резерв."}).waitFor();
        assert.equal(await page.getByText("Исходный резерв: "+buyer.hold,{exact:true}).count(),0);
        await context.addCookies([{name:buyer.cookie.slice(0,split),value:buyer.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
        await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
        await page.getByText("Исходный резерв: "+buyer.hold,{exact:true}).waitFor();

        assert.equal(await page.getByRole("button",{name:"Открыть карточку текущего мероприятия"}).count(),0);
        await page.getByText("Возврат подтверждён банком.",{exact:true}).waitFor();
        assert.equal(await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),0);
        await page.getByRole("link",{name:"Вернуться к покупкам мероприятий"}).click();
        await panel.getByRole("button",{name:"Проверить мероприятия"}).click();
        await panel.getByText("Возврат подтверждён банком.").waitFor();

       }
       if(index===2)await panel.getByText("Нет платных резервов на этой странице.").waitFor();
       console.log("REAL_WEB_HISTORY_OK",index,viewport.width);
     }finally{await context.close()}
   }
   console.log("REAL_NATIVE_HISTORY_OK",index);
 }
 const buyer=buyers[2],event=buyers[0].event,session={baseURL:api,sessionCookie:buyer.cookie};
 const empty=await readNativeLiveSeat(session,event,()=>true);assert.equal(empty.hold,null);
 const reserved=await readNativeLiveSeat(session,event,()=>true,{kind:"RESERVE",basis:empty,key:nativeLiveSeatKey(event)});
 assert.equal(reserved.hold.state,"ACTIVE");assert.equal(reserved.hold.payment_available,false);assert.equal(reserved.mutationConfirmed,true);
 const cancelled=await readNativeLiveSeat(session,event,()=>true,{kind:"CANCEL",basis:reserved});
 assert.equal(cancelled.hold.state,"CANCELLED");assert.equal(cancelled.hold.id,reserved.hold.id);assert.equal(cancelled.mutationConfirmed,true);
 console.log("REAL_NATIVE_SEAT_RESERVE_CANCEL_OK");
 for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const split=buyer.cookie.indexOf("=");
   await context.addCookies([{name:buyer.cookie.slice(0,split),value:buyer.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   const page=await context.newPage();await page.goto(tlsBase+"/live-events/"+event);
   const cross=await context.request.post(tlsBase+"/v1/live-events/"+event+"/seat-hold",{headers:{Origin:"https://foreign.example","Idempotency-Key":"foreign-origin-test-1234"}});
   assert.equal(cross.status(),403);
   await page.getByRole("button",{name:"Временно зарезервировать место (до 10 минут, без оплаты)"}).click();
   await page.getByRole("button",{name:"Снять резерв"}).waitFor();
   await page.getByText("Место временно зарезервировано. Оплата и доступ к мероприятию не предоставлены.",{exact:true}).waitFor();
   await page.getByText("Новая оплата недоступна.",{exact:true}).waitFor();
   await page.getByRole("button",{name:"Снять резерв"}).click();
   await page.getByText("Резерв снят. Оплата не начата.",{exact:true}).waitFor();
   await page.getByText("Исходный резерв снят.",{exact:true}).waitFor();
   assert.equal(await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),0);
   console.log("REAL_WEB_SEAT_RESERVE_CANCEL_OK",viewport.width);
  }finally{await context.close()}
 }
 }
 }finally{await browser.close()}
}finally {web.kill("SIGTERM");if(web.exitCode===null)await new Promise(resolve=>web.once("exit",resolve));await new Promise(resolve=>proxy.close(resolve));rmSync(temp,{recursive:true,force:true})}
