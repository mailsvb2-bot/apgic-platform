// Isolated real signed HTTP + production Next + synthetic connector. No external navigation.
import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {listNativePersonas,readNativeActivePersona} from "../../mobile/src/mobile-persona-client.ts";

const api=process.env.APGIC_PERSONA_RECOVERY_TEST_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_PERSONA_RECOVERY_TEST_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
assert.match(fixture.identity,/^[0-9a-f-]{36}$/);
const web=await startOwnedNext({api,readyPath:"/avatar",prefix:"apg-persona-browser-"});
const {tlsBase:tls}=web;
const signed = cookie => (url,init={}) => fetch(url,{...init,headers:{...(init.headers||{}),Cookie:cookie}});
async function setCookie(context,value){
 const split=value.indexOf("=");
 await context.clearCookies();
 await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tls,secure:true,httpOnly:true,sameSite:"Lax"}]);
}
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const [index,viewport] of [{width:1440,height:900},{width:390,height:844}].entries()){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try {
   await context.route("**/*",route=>new URL(route.request().url()).hostname==="127.0.0.1"?route.continue():route.abort());
   await setCookie(context,fixture.owner_cookie);
   const page=await context.newPage();
   const start=page.getByRole("button",{name:"Начать и использовать 1 ИИ-сессию"});
   const end=page.getByRole("button",{name:"Завершить и очистить разговор"});
   let starts=0,actualSession="";
   let acknowledge; const lostAcknowledgement=new Promise(resolve=>{acknowledge=resolve});
   await page.route("**/v1/avatar-sessions",async route=>{
     if(route.request().method()!=="POST")return route.continue();
     starts++;
     const actual=await route.fetch();
     assert.equal(actual.status(),201);
     const result=await actual.json();
     actualSession=result.session.session_id;
     await route.abort(); // simulate only lost acknowledgement after actual committed write
     acknowledge();
   });
   await page.goto(tls+"/avatar");
   const catalog=await listNativePersonas(api,signed(fixture.owner_cookie));
   assert.equal(catalog.admission.identity_id,fixture.identity);
   assert.equal(catalog.admission.available_units,3-index);
   await start.click();
   await page.getByRole("button",{name:"Проверить начатую сессию"}).waitFor();
   await lostAcknowledgement;
   const beforeReload=await readNativeActivePersona(api,signed(fixture.owner_cookie),fixture.identity);
   assert.equal(beforeReload?.session_id,actualSession,"write must be committed before simulating reload");
   await page.reload();
   await end.waitFor();
   assert.equal(starts,1);
   const native=await readNativeActivePersona(api,signed(fixture.owner_cookie),fixture.identity);
   assert.equal(native.session_id,actualSession);
   assert.equal((await listNativePersonas(api,signed(fixture.owner_cookie))).admission.available_units,2-index);
   await assert.rejects(readNativeActivePersona(api,signed(fixture.foreign_cookie),fixture.identity));
   await setCookie(context,fixture.foreign_cookie);
   await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await end.waitFor({state:"detached"});
   await setCookie(context,fixture.owner_cookie);
   await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await end.waitFor();
   await end.click();
   await end.waitFor({state:"detached"});
   assert.equal(await readNativeActivePersona(api,signed(fixture.owner_cookie),fixture.identity),null);
   assert.equal(starts,1);
   console.log("REAL_SIGNED_PERSONA_PACKAGE_BROWSER_OK",viewport.width,actualSession);
  }finally{await context.close()}
 }
 }finally{await browser.close()}
}finally{await web.close();}
