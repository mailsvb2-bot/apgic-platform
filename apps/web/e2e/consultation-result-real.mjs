import assert from "node:assert/strict";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {chromium} from "@playwright/test";
import {readConsultationReadiness,readProviderConsultationResult} from "../../mobile/src/consultation-journey-client.ts";
const api=process.env.APGIC_RESULT_ORIGIN,f=JSON.parse(process.env.APGIC_RESULT_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const roles=[{role:"CLIENT",id:f.owner,cookie:f.ownerCookie,path:"/bookings/"},{role:"SPECIALIST",id:f.specialist,cookie:f.specialistCookie,path:"/specialist/consultations/"}];
for(const actor of roles){
 const config={baseURL:api,sessionCookie:actor.cookie,expectedIdentity:actor.id};
 assert.equal((await readConsultationReadiness(config,f.booking)).role,actor.role);
 const actual=await readProviderConsultationResult(config,f.booking);
 assert.equal(actual.state,"COMPLETED");assert.equal(actual.completion_evidence_ref,"provider-evidence/ENDED/SYSTEM");
}
const web=await startOwnedNext({api,readyPath:"/bookings/"+f.booking,prefix:"apg-result-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440])for(const actor of roles){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  let release;const stalled=new Promise(r=>{release=r});
  let releaseBackground,gotBackground;const backgroundStalled=new Promise(r=>{releaseBackground=r}),backgroundReceived=new Promise(r=>{gotBackground=r});
  const exercisePolling=width===390&&actor.role==="CLIENT";
  let backgroundReads=0;
  try{
   const split=actor.cookie.indexOf("=");
   await context.addCookies([{name:actor.cookie.slice(0,split),value:actor.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   const page=await context.newPage();
   let feedbackReads=0;page.on("request",r=>{if(r.url().includes("/specialist-feedback"))feedbackReads++;});
   let reads=0,got;const received=new Promise(r=>{got=r});
   // Hold the explicit read independently from the automatic result polling.
   await page.route("**/v1/consultations/"+f.booking+"/result",async route=>{
    if(route.request().headers().accept!=="application/json"){
     if(exercisePolling&&++backgroundReads===1){
      const response=await route.fetch({maxRedirects:0});assert.equal(response.status(),200);assert.equal((await response.json()).state,"COMPLETED");
      gotBackground();await backgroundStalled;return route.abort("failed").catch(()=>{});
     }
     return route.continue();
    }
    reads++;if(reads===1){const response=await route.fetch({maxRedirects:0});assert.equal(response.status(),200);assert.equal((await response.json()).state,"COMPLETED");got();await stalled;return route.abort("failed").catch(()=>{});}
    return route.continue();
   });
   await page.goto(tlsBase+actor.path+f.booking);
   const panel=page.getByRole("region",{name:"Результат консультации"});
   await panel.getByRole("button",{name:"Проверить результат консультации"}).click();
   await received;
   if(exercisePolling)await backgroundReceived;
   await panel.getByRole("alert").filter({hasText:"Не удалось подтвердить результат на сервере."}).waitFor({timeout:14000});
   assert.equal(reads,1);release();
   if(exercisePolling)releaseBackground();
   await panel.getByRole("button",{name:"Проверить результат консультации"}).click();
   await panel.getByText("Состояние консультации: Завершена.",{exact:true}).waitFor();
   await panel.getByText("Подтверждение провайдера: provider-evidence/ENDED/SYSTEM.",{exact:true}).waitFor();
   if(actor.role==="CLIENT"){
    assert.equal(await panel.getByRole("link",{name:"Посмотреть консультацию в истории личного кабинета"}).getAttribute("href"),"/personal#personal-history");
    if(exercisePolling){
      await page.getByRole("region",{name:"Готовность участников и личный отклик"}).getByRole("heading",{name:"Мой отклик после консультации"}).waitFor({timeout:18000});
      assert.ok(backgroundReads>=2);
      console.log("REAL_SIGNED_WEB_CONSULTATION_RESULT_POLLING_OK");
    }
   }else{
    assert.equal(await panel.getByRole("link",{name:"Посмотреть хронологию этой консультации"}).getAttribute("href"),"#consultation-history");
    assert.equal(await panel.getByRole("link",{name:"Посмотреть консультацию в истории личного кабинета"}).count(),0);
    assert.equal(await panel.getByRole("region",{name:"Оценка завершённой консультации"}).count(),0);
    await panel.getByRole("link",{name:"Посмотреть хронологию этой консультации"}).click();
    await page.getByRole("region",{name:"Хронология сеанса"}).getByRole("button",{name:"Проверить историю сеанса"}).click();
    await page.getByRole("region",{name:"Хронология сеанса"}).getByText(/Статус сеанса: Завершён/).waitFor();
    assert.equal(feedbackReads,0);
   }
   assert.equal(reads,2);
   console.log("REAL_SIGNED_WEB_CONSULTATION_RESULT_OK",actor.role,width);
  }finally{release();releaseBackground();await context.close();}
 }}finally{await browser.close();}
}finally{await web.close();}
for(const actor of roles){
 const config={baseURL:api,sessionCookie:actor.cookie,expectedIdentity:actor.id};
 const readers=[readConsultationReadiness,readProviderConsultationResult];
 await Promise.all(readers.map(async reader=>{
  let got=false,signal;
  await assert.rejects(reader(config,f.booking,async(url,init)=>{
   signal=init.signal;const response=await fetch(url,init);assert.equal(response.status,200);
   const payload=await response.json();assert.equal(payload.booking_id,f.booking);got=true;return new Promise(()=>{});
  }),/CONSULT_EVIDENCE_TIMEOUT/);
  assert.equal(got,true);assert.equal(signal.aborted,true);
  const fresh=await reader(config,f.booking);assert.equal(fresh.booking_id,f.booking);
 }));
 assert.equal((await readConsultationReadiness(config,f.booking)).role,actor.role);
 assert.equal((await readProviderConsultationResult(config,f.booking)).state,"COMPLETED");
 console.log("REAL_SIGNED_NATIVE_CONSULTATION_RESULT_OK",actor.role);
}
