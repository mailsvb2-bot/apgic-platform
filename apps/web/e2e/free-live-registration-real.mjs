// Actual signed HTTP/PG and production Next on localhost only. No provider handoff.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {readNativeRegistrationScope,changeNativeFreeRegistration} from "../../mobile/src/native-live-registration-client.ts";
import {readNativeEntitlementHistory,cancelNativeFreeRegistrationFromHistory,reregisterNativeFreeRegistrationFromHistory} from "../../mobile/src/native-purchased-entitlements.ts";
import {sameFreeRegistrationEpisode} from "../../../packages/contracts/src/free-live-registration.ts";

const api=process.env.APGIC_FREE_LIVE_REGISTRATION_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_FREE_LIVE_REGISTRATION_FIXTURE||"null");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
assert.ok(fixture?.event&&fixture.identity&&fixture.cookie);
const {event,identity,cookie}=fixture,path="/v1/live-events/"+event;
const session={baseURL:api,sessionCookie:cookie};
const current=()=>true;
let scope=await readNativeRegistrationScope(session,event,current);
assert.equal(scope.identity,identity);assert.equal(scope.conditional,true);assert.equal(scope.registration.state,"CANCELLED");
let writes=0;
const lost=async(url,init)=>{
 const response=await fetch(url,init);
 if(init?.method==="POST"){writes++;assert.ok(response.ok);throw new Error("synthetic lost successful acknowledgement");}
 return response;
};
const registered=await changeNativeFreeRegistration(session,event,scope,"registrations",current,lost);
assert.equal(registered.state,"REGISTERED");assert.equal(writes,1);
const history=async()=>await readNativeEntitlementHistory(session,identity,"free-live-event-registrations","",current);
const before=await history();
const clicked=before.page.items.find(item=>sameFreeRegistrationEpisode(item,registered));
assert.ok(clicked);assert.equal(clicked.registration_state,"REGISTERED");
const withdrawn=await cancelNativeFreeRegistrationFromHistory(session,identity,"",clicked,current,lost);
assert.equal(withdrawn.page.items.find(item=>sameFreeRegistrationEpisode(item,clicked)).registration_state,"CANCELLED");
assert.equal(writes,2);
const noWrite=async(url,init)=>{
 if(init?.method==="POST")assert.fail("stale or foreign native mutation");
 return fetch(url,init);
};
scope=await readNativeRegistrationScope(session,event,current);
const again=await changeNativeFreeRegistration(session,event,scope,"registrations",current,lost);
assert.equal(writes,3);assert.equal(again.id,registered.id);assert.ok(!sameFreeRegistrationEpisode(again,clicked));
await assert.rejects(cancelNativeFreeRegistrationFromHistory(session,identity,"",clicked,current,noWrite));
const currentClicked=(await history()).page.items.find(item=>sameFreeRegistrationEpisode(item,again));
assert.ok(currentClicked);
await assert.rejects(cancelNativeFreeRegistrationFromHistory({baseURL:api,sessionCookie:fixture.foreign_cookie},identity,"",currentClicked,current,noWrite));
assert.equal(writes,3);
const currentCanceled=await cancelNativeFreeRegistrationFromHistory(session,identity,"",currentClicked,current,lost);
assert.equal(currentCanceled.page.items.find(item=>sameFreeRegistrationEpisode(item,again)).registration_state,"CANCELLED");
assert.equal(writes,4);
console.log("REAL_SIGNED_NATIVE_FREE_REGISTRATION_HISTORY_CANCEL_AND_ACK_RECOVERY_OK");

const canceledClick=currentCanceled.page.items.find(item=>sameFreeRegistrationEpisode(item,again));
assert.ok(canceledClick);
await assert.rejects(reregisterNativeFreeRegistrationFromHistory({baseURL:api,sessionCookie:fixture.foreign_cookie},identity,"",canceledClick,current,noWrite));
const rejoined=await reregisterNativeFreeRegistrationFromHistory(session,identity,"",canceledClick,current,lost);
const rejoinedClick=rejoined.page.items.find(item=>item.event_id===event&&item.id===canceledClick.id);
assert.ok(rejoinedClick);assert.equal(rejoinedClick.registration_state,"REGISTERED");assert.ok(!sameFreeRegistrationEpisode(rejoinedClick,canceledClick));assert.equal(writes,5);
await assert.rejects(reregisterNativeFreeRegistrationFromHistory(session,identity,"",canceledClick,current,noWrite));
const finalCanceled=await cancelNativeFreeRegistrationFromHistory(session,identity,"",rejoinedClick,current,lost);
assert.equal(finalCanceled.page.items.find(item=>sameFreeRegistrationEpisode(item,rejoinedClick)).registration_state,"CANCELLED");assert.equal(writes,6);
console.log("REAL_SIGNED_NATIVE_FREE_HISTORY_REREGISTER_CANCEL_OK");
if(process.env.APGIC_RUN_FREE_LIVE_REGISTRATION_NATIVE_ONLY==="1")process.exit(0);
const {chromium}=await import("@playwright/test");

const port=43375,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43376";
const temp=mkdtempSync(join(tmpdir(),"apg-free-registration-tls-"));
const cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{
 const upstream=request(base+req.url,{method:req.method,headers:req.headers},result=>{res.writeHead(result.statusCode??502,result.headers);result.pipe(res)});
 upstream.on("error",()=>{res.writeHead(502);res.end()});req.pipe(upstream);
});
await new Promise(resolve=>proxy.listen(43376,"127.0.0.1",resolve));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try {
 let ready=false;
 for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready,"Next production application did not start");
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  const setCookie=async(value)=>{const split=value.indexOf("=");await context.clearCookies();await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);};
  try{
   await setCookie(cookie);
   const page=await context.newPage();await page.goto(tlsBase+"/live-events/"+event);
   const joinButton=page.getByRole("button",{name:"Зарегистрироваться бесплатно"}),cancelButton=page.getByRole("button",{name:"Отменить регистрацию"});
   await joinButton.waitFor();
   let posts=0;
   // Legacy routes must not be used, even after a successful capability read.
   for(const action of ["registrations","unregister"]){
    await page.route("**"+path+"/"+action,async route=>{assert.fail("new Web client attempted legacy mutation "+route.request().url());});
   }
   for(const action of ["registrations","unregister"]){
    await page.route("**"+path+"/"+action+"/conditional-v1",async route=>{
     assert.equal(route.request().method(),"POST");assert.equal(route.request().headers()["x-live-identity"],identity);
     assert.ok(route.request().headers()["x-live-registration"]);assert.ok(route.request().headers()["x-live-registered-at"]);
     const response=await route.fetch();assert.ok(response.ok(),"actual conditional owner rejected mutation "+response.status());posts++;await route.abort("failed");
    });
   }
   await joinButton.click();await cancelButton.waitFor();await page.getByText("Текущая регистрация подтверждена.",{exact:true}).waitFor();assert.equal(posts,1);
   await page.goto(tlsBase+"/personal");
   const personalHistory=page.getByRole("region",{name:"Мои бесплатные мероприятия"});
   await personalHistory.getByRole("button",{name:"Проверить мероприятия"}).click();
   const selectedEvent=personalHistory.getByRole("link",{name:"Открыть мероприятие"}).and(personalHistory.locator('a[href="/live-events/'+event+'"]'));
   await selectedEvent.click();await cancelButton.waitFor();
   await cancelButton.click();await joinButton.waitFor();await page.getByText("Текущая регистрация отменена.",{exact:true}).waitFor();assert.equal(posts,2);
   await page.goto(tlsBase+"/personal");await personalHistory.getByRole("button",{name:"Проверить мероприятия"}).click();
   await personalHistory.getByText("Вы отменили регистрацию.",{exact:true}).waitFor();
   await selectedEvent.click();await joinButton.waitFor();
   await page.unroute("**"+path+"/registrations/conditional-v1");await page.unroute("**"+path+"/unregister/conditional-v1");
   // A concurrent account switch during the actual POST response cannot
   // expose the previous user's record or acknowledge it in the new view.
   let committed;
   const mutationReached=new Promise(resolve=>{committed=resolve});
   // The register button already exists before the click. Wait for the
   // actual committed mutation and the new account's authoritative readback,
   // not its pre-existing text, before checking the switched view.
   const foreignRead=page.waitForResponse(response=>new URL(response.url()).pathname===path+"/registration"&&response.status()===404&&response.request().headers()["x-live-identity"]===fixture.foreign_identity);
   await page.route("**"+path+"/registrations/conditional-v1",async route=>{
    assert.equal(route.request().method(),"POST");assert.equal(route.request().headers()["x-live-identity"],identity);
    const response=await route.fetch();assert.ok(response.ok());posts++;committed();
    await setCookie(fixture.foreign_cookie);
    await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
    await route.fulfill({response}).catch(()=>{});
   });
   await joinButton.click();await Promise.all([mutationReached,foreignRead]);
   await page.waitForFunction(()=>[...document.querySelectorAll("main button")].some(button=>button.textContent==="Зарегистрироваться бесплатно"&&!button.disabled));
   assert.equal(await page.getByText("Текущая регистрация подтверждена.",{exact:true}).count(),0);
   assert.equal(await cancelButton.count(),0);assert.equal(posts,3);
   await page.unroute("**"+path+"/registrations/conditional-v1");await setCookie(cookie);await page.goto(tlsBase+"/live-events/"+event);
   await cancelButton.waitFor();await cancelButton.click();await joinButton.waitFor();
   console.log("REAL_WEB_FREE_REGISTRATION_ACK_AND_SWITCH_OK",viewport.width);
  }finally{await context.close();}
 }
 }finally{await browser.close();}
}finally{web.kill("SIGTERM");await new Promise(resolve=>proxy.close(resolve));rmSync(temp,{recursive:true,force:true});}
