// Real signed conformance capture -> actual provider completion on isolated PG.
import assert from "node:assert/strict";
import {writeFile,access} from "node:fs/promises";
import {join} from "node:path";
import {setTimeout as delay} from "node:timers/promises";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {createNativeConsultationReadOwner,readConsultationReadiness,readProviderConsultationResult} from "../../mobile/src/consultation-journey-client.ts";
const api=process.env.APGIC_BOOKING_FOREGROUND_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_BOOKING_FOREGROUND_FIXTURE||"{}");
const barrier=process.env.APGIC_BOOKING_FOREGROUND_BARRIER;
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);assert.ok(barrier);
const web=await startOwnedNext({api,readyPath:"/bookings/"+fixture.booking,prefix:"apg-confirmed-foreground-"});
const contexts=[];let browser,nativeReadOwner,releaseNative;
try{
 browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 const pages=[];
 for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});contexts.push(context);
  const split=fixture.ownerCookie.indexOf("=");
  await context.addCookies([{name:fixture.ownerCookie.slice(0,split),value:fixture.ownerCookie.slice(split+1),url:web.tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
  await context.route("**/*",route=>new URL(route.request().url()).origin===web.tlsBase?route.continue():route.abort());
  const p=await context.newPage();p.setDefaultTimeout(15000);
  const writes=[];let details=0;
  p.on("request",r=>{const path=new URL(r.url()).pathname;if(path.startsWith("/v1/")&&r.method()!=="GET")writes.push([r.method(),path]);if(path==="/v1/bookings/"+fixture.booking&&r.method()==="GET")details++;});
  await p.goto(web.tlsBase+"/bookings/"+fixture.booking);
  await p.getByRole("heading",{name:"Запись подтверждена"}).waitFor();
  await p.getByText("Списание подтверждено провайдером.",{exact:true}).waitFor();
  const journey=p.getByRole("region",{name:"Готовность участников и личный отклик"});
  await journey.waitFor();
  await journey.evaluate(el=>{el.dataset.testMountIdentity="preserve";});
  const prior=details;
  const refreshed=p.waitForResponse(r=>new URL(r.url()).pathname==="/v1/bookings/"+fixture.booking&&r.request().method()==="GET",{timeout:5000});
  const orderRefreshed=p.waitForResponse(r=>new URL(r.url()).pathname==="/v1/bookings/"+fixture.booking+"/order"&&r.request().method()==="GET",{timeout:5000});
  // Focus the existing tab without recreating the independently owned room UI.
  await p.evaluate(()=>window.dispatchEvent(new Event("focus")));
  // Baseline deliberately fails here: confirmed bookings never refresh.
  const [detailResponse,orderResponse]=await Promise.all([refreshed,orderRefreshed]);
  assert.ok(detailResponse.ok()&&orderResponse.ok());
  await orderResponse.finished();await p.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
  await p.waitForFunction(()=>document.querySelector('[data-test-mount-identity="preserve"]')!==null);
  assert.ok(details>prior,"confirmed booking must re-read after return to the tab");
  assert.equal(await journey.getAttribute("data-test-mount-identity"),"preserve","unchanged confirmed booking must retain its consultation component");
  assert.deepEqual(writes,[]);
  if(width===390){
   // The actual owner order is available, but this foreground transport loses
   // the response. No stale payment claim or new room action; retain the
   // mounted presentation and recover by the same canonical GET.
   const orderPath="**/v1/bookings/"+fixture.booking+"/order";
   await p.route(orderPath,async route=>{const original=await route.fetch();assert.ok(original.ok());await route.fulfill({status:503,body:"synthetic read disruption"});},{times:1});
   await p.evaluate(()=>window.dispatchEvent(new Event("focus")));
   await p.getByRole("alert").filter({hasText:"Платёжные сведения не удалось проверить"}).waitFor();
   assert.equal(await p.getByText("Списание подтверждено провайдером.",{exact:true}).count(),0);
   assert.equal(await journey.getAttribute("data-test-mount-identity"),"preserve");
   assert.equal(await p.getByRole("button",{name:"Получить вход в консультацию"}).count(),0);
   await p.evaluate(()=>window.dispatchEvent(new Event("focus")));
   await p.getByText("Списание подтверждено провайдером.",{exact:true}).waitFor();
   assert.equal(await journey.getAttribute("data-test-mount-identity"),"preserve");
   assert.deepEqual(writes,[]);
   console.log("REAL_SIGNED_WEB_BOOKING_FOREGROUND_ORDER_RECOVERY_OK");
  }
  pages.push({width,p,writes});
 }
 // In parallel, exercise the actual Native read owner with the same signed
 // fixture and real HTTP transport. Hold a *parsed* pre-background snapshot
 // until the canonical provider completion; no test-only mutation endpoint.
 const nativeConfig={baseURL:api,sessionCookie:fixture.ownerCookie};
 const nativeRequests=[],nativeApplied=[];
 let nativeReads=0,nativeOld;
 const signedTransport=(url,init)=>{nativeRequests.push([init.method,new URL(url).pathname]);return fetch(url,init);};
 const gate=new Promise(resolve=>{releaseNative=resolve;});
 nativeReadOwner=createNativeConsultationReadOwner({foreground:true,mutationBusy:()=>false,stale:()=>{},read:async current=>{
  const number=++nativeReads;
  const snapshot=await readConsultationReadiness(nativeConfig,fixture.booking,signedTransport);
  if(number===1){nativeOld=snapshot;await gate;}
  if(!current())return;
  const result=await readProviderConsultationResult(nativeConfig,fixture.booking,signedTransport);
  if(current())nativeApplied.push([snapshot.booking_state,result.state,Boolean(result.completion_evidence_ref)]);
 }});
 nativeReadOwner.request();
 const nativeBefore=Date.now()+10000;
 while(!nativeOld){if(Date.now()>nativeBefore)throw Error("Native signed initial read missing");await delay(20);}
 assert.equal(nativeOld.booking_state,"CONFIRMED");
 nativeReadOwner.foreground(false);
 nativeReadOwner.foreground(true);
 assert.equal(nativeReads,1);
 assert.deepEqual(nativeApplied,[]);
 await writeFile(join(barrier,"ready"),"ready",{flag:"wx"});
 const stop=Date.now()+90000;
 while(true){
  const cancelled=await access(join(barrier,"cancelled")).then(()=>true,()=>false);
  if(cancelled)throw Error("canonical fixture cancelled");
  try{await access(join(barrier,"completed"));break;}catch{if(Date.now()>stop)throw Error("canonical completion barrier timed out");await delay(100);}
 }
 releaseNative();
 const nativeAfter=Date.now()+10000;
 while(!nativeApplied.length){if(Date.now()>nativeAfter)throw Error("Native signed foreground completion missing");await delay(20);}
 assert.equal(nativeReads,2);
 assert.deepEqual(nativeApplied,[["COMPLETED","COMPLETED",true]]);
 assert.deepEqual(nativeRequests,[
  ["GET","/v1/consultations/"+fixture.booking+"/ready"],
  ["GET","/v1/consultations/"+fixture.booking+"/ready"],
  ["GET","/v1/consultations/"+fixture.booking+"/result"]
 ]);
 console.log("REAL_SIGNED_NATIVE_CONSULTATION_FOREGROUND_OK");
 for(const {width,p,writes} of pages){
  await p.bringToFront();await p.evaluate(()=>window.dispatchEvent(new Event("focus")));
  await p.getByRole("heading",{name:"Запись завершена"}).waitFor({timeout:10000});
  assert.equal(await p.getByRole("heading",{name:"Запись подтверждена"}).count(),0);
  await p.getByText("Списание подтверждено провайдером.",{exact:true}).waitFor();
  assert.equal(await p.getByRole("button",{name:"Получить вход в консультацию"}).count(),0);
  assert.deepEqual(writes,[]);
  console.log("REAL_SIGNED_WEB_BOOKING_CONFIRMED_FOREGROUND_OK",width);
 }
}finally{nativeReadOwner?.dispose();releaseNative?.();for(const context of contexts)await context.close();if(browser)await browser.close();await web.close();}
