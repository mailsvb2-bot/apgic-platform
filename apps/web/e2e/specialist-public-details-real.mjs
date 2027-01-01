import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
const api=process.env.APGIC_DETAILS_TEST_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_DETAILS_TEST_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const web=await startOwnedNext({api,readyPath:"/specialist",prefix:"apg-details-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(fixture.cookie);const page=await context.newPage();await page.goto(tlsBase+"/specialist");
   await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"О себе"}).click();
   const title=page.getByLabel("Короткое профессиональное описание");await title.waitFor();
   let writes=0,lose=true;
   await page.route("**/v1/specialist/public-details/confirmed-owner",async r=>{
    if(r.request().method()==="PUT"){writes++;if(lose){lose=false;const response=await r.fetch();assert.equal(response.status(),200);return r.abort("connectionreset");}}
    return r.continue();
   });
   await title.fill("Браузер "+width);await page.getByRole("button",{name:"Сохранить описание"}).click();
   await page.getByText("Описание сохранено и повторно загружено с сервера.",{exact:false}).waitFor();assert.equal(writes,1);
   const endpoint=api+"/v1/specialist/public-details/confirmed-owner",headers={Cookie:fixture.cookie,"X-Specialist-Details-Identity":fixture.owner,"Content-Type":"application/json"};
   const stored=await (await fetch(endpoint,{headers})).json();assert.equal(stored.details.headline,"Браузер "+width);
   await title.fill("Черновик "+width);
   const external=await fetch(endpoint,{method:"PUT",headers,body:JSON.stringify({expected:{profile_id:stored.profile_id,revision:stored.revision},details:{...stored.details,headline:"Другое устройство "+width}})});assert.equal(external.status,200);
   await page.getByRole("button",{name:"Сохранить описание"}).click();await page.getByRole("region",{name:"Актуальная анкета на сервере"}).waitFor();
   assert.equal(await title.inputValue(),"Черновик "+width);assert.equal(writes,1);
   await page.getByRole("button",{name:"Оставить мой черновик"}).click();assert.equal(writes,1);
   await page.getByRole("button",{name:"Сохранить описание"}).click();await page.getByText("Описание сохранено и повторно загружено с сервера.",{exact:false}).waitFor();assert.equal(writes,2);
   const final=await (await fetch(endpoint,{headers})).json();assert.equal(final.details.headline,"Черновик "+width);
   await setCookie(fixture.foreignCookie);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await title.waitFor({state:"detached"});assert.equal(await page.getByRole("button",{name:"Сохранить описание"}).count(),0);
   console.log("REAL_SIGNED_SPECIALIST_DETAILS_LOST_ACK_CONFLICT_SWITCH_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{await web.close();}
