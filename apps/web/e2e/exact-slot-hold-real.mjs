import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {reserveNativePublicSlot} from "../../mobile/src/mobile-specialist-directory.ts";

const api=process.env.APGIC_EXACT_SLOT_HOLD_ORIGIN,f=JSON.parse(process.env.APGIC_EXACT_SLOT_HOLD_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const pause=ms=>new Promise(r=>setTimeout(r,ms));
const bounded=async(task,ms,label)=>{let timer;try{return await Promise.race([task,new Promise((_,reject)=>{timer=setTimeout(()=>reject(Error(label+" deadline exceeded")),ms)})])}finally{clearTimeout(timer)}};
const harnessStarted=performance.now();
const web=await startOwnedNext({api,readyPath:"/",prefix:"apg-exact-hold-tls-",upstreamTimeoutMs:15000});
const {tlsBase}=web;
const deadline=setTimeout(()=>{console.error("EXACT_SLOT_HOLD_HARNESS_DEADLINE");web.close().then(()=>process.exit(1),()=>process.exit(1))},Math.max(0,150000-(performance.now()-harnessStarted)));
try{
 console.log("EXACT_SLOT_HOLD_STAGE_NEXT_READY");
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"],timeout:20000});
 try{for(const width of [390,1440]){
  const cookie=f["cookie"+width],owner=f["owner"+width],slot=f["slot"+width];
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();page.setDefaultTimeout(15000);
   page.on("pageerror",error=>console.error("EXACT_SLOT_HOLD_PAGE_ERROR",width,error.name,error.message.slice(0,200)));
   await page.goto(tlsBase+"/#start",{waitUntil:"load"});
   // Actual Quick Start is a meaningful React hydration proof: the
   // generated text must appear before the confirmed HelpIntent action.
   await page.getByRole("button",{name:"Тревога и стресс",exact:true}).click();
   await page.waitForFunction(()=>!!document.querySelector("#request")?.value.trim(),{timeout:15000});
   console.log("EXACT_SLOT_HOLD_STAGE_REQUEST_HYDRATED",width);
   const interpreted=page.waitForResponse(r=>new URL(r.url()).pathname==="/v1/help-intents"&&r.request().method()==="POST");
   await page.getByRole("button",{name:"Разобрать запрос"}).click();
   const intentResponse=await interpreted;assert.equal(intentResponse.status(),201);
   const confirmedIntent=await intentResponse.json();assert.equal(confirmedIntent.client_identity_id,owner);
   await page.getByRole("heading",{name:"Правильно ли мы вас поняли?"}).waitFor();
   console.log("EXACT_SLOT_HOLD_STAGE_INTENT",width);
   await page.locator('input[name="topics"][value="anxiety"]').check();
   await page.getByRole("button",{name:"Подтвердить и показать специалистов"}).click();
   await page.getByRole("button",{name:"Выбрать время у Тестовый проверенный специалист"}).click();
   const path="/v1/slot-holds/confirmed-request";
   let writes=0,reads=0,failFirst=width===1440,receipt,routeFailure;
   await page.route(url=>url.pathname===path,async route=>{
     try{const req=route.request();assert.equal(req.headers()["x-booking-identity"],owner);
     if(req.method()==="POST"){
       writes++;const body=req.postDataJSON();assert.equal(body.slot_id,slot);assert.equal(body.offer_id,f.offer);
       const response=await route.fetch({timeout:10000});assert.equal(response.status(),201,await response.text());
       receipt=await response.json();assert.equal(receipt.client_identity_id,owner);assert.equal(receipt.help_intent_id,body.help_intent_id);
       await route.abort("failed");return;
     }
     reads++;const q=new URL(req.url()).searchParams;
     assert.equal(q.get("slot_id"),slot);assert.equal(q.get("offer_id"),f.offer);assert.equal(q.get("help_intent_id"),receipt.help_intent_id);
     if(failFirst){failFirst=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});return;}
     await route.continue();
     }catch(error){routeFailure??=error;console.error("EXACT_SLOT_HOLD_ROUTE_FAILURE",width,error.name,error.message.slice(0,400));await route.abort("failed").catch(()=>{});}
   });
   await page.locator('button[data-slot-id="'+slot+'"]').click();
   if(width===1440)await page.getByRole("button",{name:"Проверить резерв",exact:true}).click();
   await page.getByRole("heading",{name:"Слот удерживается"}).waitFor();
   assert.equal(await page.evaluate(()=>sessionStorage.getItem("apgic:current-hold-id")),receipt.id);
   if(routeFailure)throw routeFailure;assert.equal(writes,1);assert.equal(reads,width===1440?2:1);
   const nativeReceipt=await reserveNativePublicSlot({baseURL:api,sessionCookie:cookie},receipt.help_intent_id,slot,owner,f.offer,()=>true,async(input,init)=>{
     assert.equal(init?.method,"GET");return fetch(input,init)
   },true);
   assert.equal(nativeReceipt.id,receipt.id);assert.equal(nativeReceipt.booking_id,receipt.booking_id);
   console.log("REAL_WEB_EXACT_SLOT_HOLD_OK",width);
   console.log("REAL_SIGNED_NATIVE_EXACT_SLOT_HOLD_OK",width);
  }catch(error){console.error("EXACT_SLOT_HOLD_JOURNEY_FAILURE",width,error.name,error.message.slice(0,500));throw error}finally{await bounded(context.close(),5000,"context close")}
 }}finally{await bounded(browser.close(),7000,"browser close")}
}finally{try{await web.close();}finally{clearTimeout(deadline)}}
