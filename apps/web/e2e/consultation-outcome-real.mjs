import assert from "node:assert/strict";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {chromium} from "@playwright/test";
import {readClientOutcome,readConsultationReadiness,readProviderConsultationResult,recordClientOutcome} from "../../mobile/src/consultation-journey-client.ts";
import {createConsultationViewAuthority,prepareConsultationOutcome,submitVerifiedConsultationOutcome} from "../../../packages/contracts/src/consultation-access.ts";
const api=process.env.APGIC_OUTCOME_ORIGIN,f=JSON.parse(process.env.APGIC_OUTCOME_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native={baseURL:api,sessionCookie:f.ownerCookie,expectedIdentity:f.owner};
assert.equal(await readClientOutcome(native,f.booking),null);
const web=await startOwnedNext({api,readyPath:"/bookings/"+f.booking,prefix:"apg-outcome-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  let release;const stalled=new Promise(r=>{release=r});
  let postRelease;const postStalled=new Promise(r=>{postRelease=r});
  try{
   const split=f.ownerCookie.indexOf("=");
   await context.addCookies([{name:f.ownerCookie.slice(0,split),value:f.ownerCookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   const page=await context.newPage();
   const path="**/v1/consultations/"+f.booking+"/outcome";
   let reads=0,writes=0,first,gotRead,gotWrite;
   const readReceived=new Promise(r=>{gotRead=r}),writeReceived=new Promise(r=>{gotWrite=r});
   await page.route(path,async route=>{
    if(route.request().method()==="GET"){
     reads++;if(reads===1){const r=await route.fetch({maxRedirects:0});assert.equal(r.status(),width===390?404:200);gotRead();await stalled;return route.abort("failed").catch(()=>{});}
     return route.continue();
    }
    writes++;
    const data=route.request().postDataJSON();
    if(writes===1){first=data;const r=await route.fetch({maxRedirects:0});assert.equal(r.status(),200);gotWrite();await postStalled;return route.abort("failed").catch(()=>{});}
    assert.deepEqual(data,first);return route.continue();
   });
   await page.goto(tlsBase+"/bookings/"+f.booking);
   const panel=page.getByRole("region",{name:"Готовность участников и личный отклик"});
   await panel.getByText("Проверяем сохранённый отклик…",{exact:true}).waitFor();
   await readReceived;
   await panel.getByRole("button",{name:"Повторить проверку отклика"}).waitFor({timeout:14000});
   assert.equal(reads,1);release();
   await panel.getByRole("button",{name:"Повторить проверку отклика"}).click();
   if(width===1440)await panel.getByRole("button",{name:"Добавить новый отклик"}).click();
   await panel.getByLabel("Изменение состояния").selectOption(width===390?"1":"2");
   await panel.getByLabel("Насколько подошёл специалист").selectOption(width===390?"4":"5");
   await panel.getByRole("button",{name:"Сохранить мой отклик"}).click();
   await writeReceived;
   await panel.getByText("Сохранение не подтверждено. Повторите отправку той же оценки.",{exact:true}).waitFor({timeout:18000});
   assert.equal(writes,1);
   postRelease();
   const expected=await readClientOutcome(native,f.booking);
   assert.equal(expected.progress,width===390?1:2);assert.equal(expected.match_satisfaction,width===390?4:5);
   await panel.getByRole("button",{name:"Повторить отправку отклика"}).click();
   await panel.getByText("Ваш отклик сохранён.",{exact:true}).waitFor();
   assert.equal(writes,2);
   console.log("REAL_SIGNED_WEB_CONSULTATION_OUTCOME_STALL_OK",width);
  }finally{release();postRelease();await context.close();}
 }}finally{await browser.close()}
}finally{await web.close()}
const after=await readClientOutcome(native,f.booking);assert.equal(after.progress,2);assert.equal(after.match_satisfaction,5);
const authority=createConsultationViewAuthority(),draft=prepareConsultationOutcome(f.booking,-1,3,after);
let writes=0,committed=false,transportSignal;
const submit=transport=>submitVerifiedConsultationOutcome(f.booking,draft,authority.capture(),
 signal=>readConsultationReadiness(native,f.booking,undefined,signal),
 signal=>readProviderConsultationResult(native,f.booking,undefined,signal),
 (value,signal)=>recordClientOutcome(native,f.booking,value.progress,value.match_satisfaction,value.idempotency_key,transport,signal));
await assert.rejects(submit(async(url,init)=>{
 writes++;transportSignal=init.signal;
 const response=await fetch(url,init);assert.equal(response.status,200);
 const receipt=await response.json();assert.equal(receipt.idempotent,false);committed=true;
 return new Promise(()=>{}); // a real committed response that never reaches native
}),/CONSULT_EVIDENCE_TIMEOUT/);
assert.equal(committed,true);assert.equal(transportSignal.aborted,true);assert.equal(writes,1);
const persisted=await readClientOutcome(native,f.booking);
assert.equal(persisted.progress,-1);assert.equal(persisted.match_satisfaction,3);
const recovered=await submit(async(url,init)=>{writes++;return fetch(url,init)});
assert.equal(recovered.idempotent,true);assert.equal(writes,2);
assert.equal(recovered.reported_at,persisted.reported_at);
console.log("REAL_SIGNED_NATIVE_CONSULTATION_OUTCOME_OK");
