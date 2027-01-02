import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {readReservations,readReservationPage,withdrawReservation,beginReservationWithdrawal,confirmReservationWithdrawal} from "../../../packages/contracts/src/reservation-withdrawal.ts";
import {readPersonalSessionJSON} from "../../mobile/src/client-personal-session.ts";
const api=process.env.APGIC_RESERVATION_TEST_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_RESERVATION_TEST_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=cookie=>(path,init)=>readPersonalSessionJSON({baseURL:api,sessionCookie:cookie},path,init??{},()=>true);
const before=(await readReservations(native(fixture.owner),fixture.hold))[0];assert.equal(before.can_withdraw,true);assert.equal(before.booking_materialized,false);
await assert.rejects(readReservations(native(fixture.foreign),fixture.hold),/RESERVATION_DENIED/);
console.log("REAL_NATIVE_HOLD_DISCOVERY_OK");
const nativeFresh=(await readReservations(native(fixture.native_owner),fixture.native_hold))[0];
let nativeWrites=0,nativeReads=0;
const nativeRequest=async(path,init)=>{
 const result=await native(fixture.native_owner)(path,init);
 if(init?.method==="POST"){nativeWrites++;assert.ok(result.ok);throw Error("discarded committed withdrawal response");}
 if(path.includes("receipt_revision=")){nativeReads++;assert.equal(path.split("receipt_revision=")[1],nativeFresh.revision);if(nativeReads===1){assert.ok(result.ok);throw Error("discarded exact receipt response");}}
 return result;
};
const nativeAttempt=await beginReservationWithdrawal(nativeRequest,nativeFresh);
await assert.rejects(confirmReservationWithdrawal(nativeRequest,nativeAttempt),/discarded exact receipt response/);
const nativeRecovered=await confirmReservationWithdrawal(nativeRequest,nativeAttempt);
assert.equal(nativeRecovered.state,"CANCELLED");assert.equal(nativeWrites,1);assert.equal(nativeReads,2);
console.log("REAL_NATIVE_WITHDRAWAL_LOST_ACK_OK");
console.log("REAL_NATIVE_WITHDRAWAL_RECEIPT_RECHECK_OK");
if(fixture.pager){const first=await readReservationPage(native(fixture.pager),fixture.page_actor);assert.equal(first.items.length,50);assert.ok(first.nextCursor);const next=await readReservationPage(native(fixture.pager),fixture.page_actor,first.nextCursor);assert.equal(next.items.length,1);assert.equal(next.items[0].hold_id,fixture.page_hold);assert.equal(next.items[0].state,"HELD");assert.equal(next.complete,true);console.log("REAL_NATIVE_RESERVATION_PAGE_OK");}
const web=await startOwnedNext({api,readyPath:"/",prefix:"apg-reservation-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   const page=await context.newPage();
   if(fixture.pager){await setCookie(fixture.pager);await page.goto(tlsBase+"/personal");const list=page.getByRole("region",{name:"Управление резервом консультации"});await list.getByRole("button",{name:"Проверить резервы"}).click();await list.getByRole("button",{name:"Следующие резервы"}).click();if(viewport.width===1440){await list.getByRole("button",{name:"Снять неоплаченный резерв"}).click();}await list.getByText("Резерв снят. Этот раздел не подтверждает возврат.",{exact:true}).waitFor();assert.equal(await list.getByRole("button",{name:"Снять неоплаченный резерв"}).count(),0);assert.equal(await list.getByRole("button",{name:"Следующие резервы"}).count(),0);await list.getByRole("button",{name:"Проверить резервы"}).click();await list.getByRole("button",{name:"Следующие резервы"}).waitFor();console.log("REAL_WEB_RESERVATION_PAGE_OK",viewport.width);}
   const holder=viewport.width===1440?fixture.owner:fixture.mobile_owner;
   const holderID=viewport.width===1440?fixture.owner_id:fixture.mobile_owner_id;
   const target=viewport.width===1440?fixture.hold:fixture.mobile_hold;
   const booking=viewport.width===1440?fixture.booking:fixture.mobile_booking;
   await setCookie(holder);await page.goto(tlsBase+"/personal");
   const panel=page.getByRole("region",{name:"Управление резервом консультации"});
   await panel.getByRole("button",{name:"Проверить резервы"}).click();
   let writes=0,reads=0,revision="";
   await page.route("**/v1/client/reservations/*/withdrawal*",async route=>{
    const req=route.request(),u=new URL(req.url());assert.equal(u.pathname,"/v1/client/reservations/"+target+"/withdrawal");assert.equal(req.headers()["x-reservation-identity"],holderID);
    if(req.method()==="POST"){writes++;revision=req.postDataJSON().revision;const committed=await route.fetch();assert.ok(committed.ok());await route.abort();return;}
    reads++;assert.equal(u.searchParams.get("receipt_revision"),revision);
    if(reads===1){const receipt=await route.fetch();assert.equal(receipt.status(),200);await route.abort("failed");return;}
    await route.continue();
   });
   await panel.getByText("Неоплаченный резерв можно снять без финансовой операции.",{exact:true}).waitFor();
   await panel.getByRole("button",{name:"Снять неоплаченный резерв"}).click();
   await panel.getByText(/Снятие резерва не подтверждено/).waitFor({timeout:10000});
   assert.equal(await panel.getByRole("button",{name:"Снять неоплаченный резерв"}).count(),0);
   assert.equal(await panel.getByRole("button",{name:"Проверить то же снятие резерва"}).count(),1);
   assert.equal(await panel.getByRole("button",{name:"Проверить резервы",exact:true}).count(),0);
   // Ordinary same-owner window focus must retain the exact attempt.
   await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
   await panel.getByRole("button",{name:"Проверить то же снятие резерва"}).waitFor();

   await panel.getByRole("button",{name:"Проверить то же снятие резерва"}).click();
   await panel.getByText("Резерв снят. Этот раздел не подтверждает возврат.",{exact:true}).waitFor();
   assert.equal(await panel.getByRole("button",{name:"Снять неоплаченный резерв"}).count(),0);
   assert.equal(writes,1);assert.equal(reads,2);console.log("REAL_WEB_WITHDRAWAL_LOST_ACK_OK",viewport.width);console.log("REAL_WEB_WITHDRAWAL_RECEIPT_RECHECK_OK",viewport.width);
   await page.unroute("**/v1/client/reservations/*/withdrawal*");
   await page.goto(tlsBase+"/bookings/"+booking);
   await page.getByText("Запись отменена",{exact:true}).waitFor();
   assert.equal(await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),0);
   console.log("REAL_WEB_RESERVATION_WITHDRAWAL_OK",viewport.width);
   if(viewport.width===390){
    assert.ok(fixture.scope_hold&&fixture.scope_owner);
    await setCookie(fixture.scope_owner);await page.goto(tlsBase+"/personal");
    const scoped=page.getByRole("region",{name:"Управление резервом консультации"});
    await scoped.getByRole("button",{name:"Проверить резервы",exact:true}).click();
    let scopeWrites=0,scopeReads=0,scopeRevision="",release,received;
    const delayed=new Promise(r=>{release=r}),waiting=new Promise(r=>{received=r});
    await page.route("**/v1/client/reservations/*/withdrawal*",async route=>{
     const req=route.request(),u=new URL(req.url());
     assert.equal(u.pathname,"/v1/client/reservations/"+fixture.scope_hold+"/withdrawal");
     assert.equal(req.headers()["x-reservation-identity"],fixture.scope_owner_id);
     if(req.method()==="POST"){scopeWrites++;scopeRevision=req.postDataJSON().revision;assert.equal((await route.fetch()).status(),200);await route.abort("failed");return;}
     scopeReads++;assert.equal(u.searchParams.get("receipt_revision"),scopeRevision);
     const receipt=await route.fetch();assert.equal(receipt.status(),200);
     if(scopeReads===1){await route.abort("failed");return;}
     received();await delayed;await route.fulfill({response:receipt}).catch(()=>{});
    });
    try{
     await scoped.getByRole("button",{name:"Снять неоплаченный резерв"}).click();
     await scoped.getByRole("button",{name:"Проверить то же снятие резерва"}).click();
     await waiting;
     await setCookie(fixture.foreign);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
     await scoped.getByRole("button",{name:"Проверить резервы",exact:true}).waitFor();
     release();
     await scoped.getByRole("button",{name:"Проверить резервы",exact:true}).click();
     await scoped.getByText("Нет доступных резервов.",{exact:true}).waitFor();
     assert.equal(await scoped.getByText("Резерв снят. Этот раздел не подтверждает возврат.",{exact:true}).count(),0);
     assert.equal(await scoped.getByRole("button",{name:"Проверить то же снятие резерва"}).count(),0);
     assert.equal(scopeWrites,1);assert.equal(scopeReads,2);
     console.log("REAL_WEB_WITHDRAWAL_RECEIPT_SCOPE_RESET_OK",viewport.width);
    }finally{release();await page.unroute("**/v1/client/reservations/*/withdrawal*");}
   }

  }finally{await context.close()}
 }
 }finally{await browser.close()}
}finally{await web.close();}
const result=await withdrawReservation(native(fixture.owner),before);
assert.equal(result.state,"CANCELLED");assert.equal(result.can_withdraw,false);assert.equal(result.booking_materialized,false);
console.log("REAL_NATIVE_WITHDRAWAL_REPLAY_OK");
