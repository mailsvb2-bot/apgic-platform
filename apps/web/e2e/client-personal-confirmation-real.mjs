import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readPersonalSessionJSON} from "../../mobile/src/client-personal-session.ts";
import {saveConfirmedPersonalPreferences,recordConfirmedPersonalCheckIn} from "../../../packages/contracts/src/client-personal-mutations.ts";
import {parseClientPersonalView,mergeHistoryPage,reconcilePersonalCheckIn} from "../../../packages/contracts/src/client-personal.ts";

const api=process.env.APGIC_PERSONAL_CONFIRMATION_ORIGIN,f=JSON.parse(process.env.APGIC_PERSONAL_CONFIRMATION_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const session={baseURL:api,sessionCookie:f.ownerCookie},foreign={baseURL:api,sessionCookie:f.foreignCookie};
const owner=f.owner,headers={"X-Client-Personal-Identity":owner};
const read=async(cursor)=>parseClientPersonalView((await readPersonalSessionJSON(session,"/v1/client/personal"+(cursor?"?history_cursor="+encodeURIComponent(cursor):""),{headers},()=>true)).value);
const before=await read();assert.equal(before.identity_id,owner);
assert.equal(before.history.some(x=>x.booking_id===f.booking),false);assert.ok(before.next_history_cursor);
const older=mergeHistoryPage(before,await read(before.next_history_cursor),before.next_history_cursor);
assert.equal(older.history.filter(x=>x.booking_id===f.booking&&x.consultation_state==="COMPLETED"&&!x.client_progress).length,1);
const foreignRead=await readPersonalSessionJSON(foreign,"/v1/client/personal",{headers},()=>true);
assert.equal(foreignRead.status,403);assert.equal(foreignRead.value,null);
const readForeign=async()=>parseClientPersonalView((await readPersonalSessionJSON(foreign,"/v1/client/personal",{},()=>true)).value);
const foreignBefore=await readForeign();assert.notEqual(foreignBefore.identity_id,owner);
let puts=0,reads=0;
const nativeTransport=(path,init)=>readPersonalSessionJSON(session,path,init,()=>true,async(url,settings)=>{
 const res=await fetch(url,settings);
 if(settings.method==="PUT"){puts++;assert.equal(res.status,200);throw Error("synthetic lost ACK");}
 reads++;return res;
});
const saved=await saveConfirmedPersonalPreferences(nativeTransport,owner,before.preferences,{...before.preferences,display_name:"Stage47 native"});
assert.equal(saved.display_name,"Stage47 native");assert.equal(puts,1);assert.equal(reads,1);
console.log("REAL_SIGNED_NATIVE_PERSONAL_PREF_ACK_CURRENT_OWNER_OK");
const port=43381,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43382";
const temp=mkdtempSync(join(tmpdir(),"apg-personal-confirmation-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43382,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const c=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const setCookie=async value=>{const split=value.indexOf("=");await c.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(f.ownerCookie);
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const p=await c.newPage();
   let prefWrites=0,checkWrites=0,legacyWrites=0;
   await p.route("**/v1/client/personal/preferences",route=>{if(route.request().method()==="PUT")legacyWrites++;return route.abort("failed")});
   await p.route("**/v1/client/personal/check-ins",route=>{if(route.request().method()==="POST")legacyWrites++;return route.abort("failed")});
   await p.route("**/v1/client/personal/preferences/confirmed-owner",async route=>{
    prefWrites++;assert.equal(route.request().headers()["x-client-personal-identity"],owner);
    const res=await route.fetch({maxRedirects:0});assert.equal(res.status(),width===1440&&prefWrites===2?403:200);
    if(width===390)return route.abort("failed");
    return route.fulfill({response:res});
   });
   await p.route("**/v1/client/personal/check-ins/confirmed-owner",async route=>{
    checkWrites++;assert.equal(route.request().headers()["x-client-personal-identity"],owner);
    const res=await route.fetch({maxRedirects:0});assert.equal(res.status(),201);
    return route.abort("failed");
   });
   await p.goto(tlsBase+"/personal");
   const panel=p.getByRole("region",{name:"Личный кабинет клиента"});
   const name=panel.getByRole("textbox",{name:"Как к вам обращаться"});
   await name.waitFor();
   await name.fill("Stage47 web "+width);await panel.getByRole("button",{name:"Сохранить настройки"}).click();
   await panel.getByText("Добро пожаловать, Stage47 web "+width+".",{exact:true}).waitFor();
   assert.equal(prefWrites,1);
   const history=panel.getByRole("region",{name:"История встреч"});
   await history.getByRole("button",{name:"Показать более ранние записи"}).click();
   if(width===390){
    await name.fill("Unsaved offpage draft");
    const button=panel.getByRole("button",{name:"Сохранить оценку"});await button.waitFor();
    await panel.getByRole("combobox",{name:/^Насколько подошёл специалист/}).selectOption("4");
    const ack=p.waitForResponse(r=>new URL(r.url()).pathname==="/v1/client/personal/check-ins/"+f.booking+"/confirmed-owner"&&r.status()===200);
    await button.click();await ack;
   }
   await panel.getByText("Контакт со специалистом: 4 из 5",{exact:false}).waitFor();
   if(width===390)assert.equal(await name.inputValue(),"Unsaved offpage draft");
   assert.equal(checkWrites,width===390?1:0);assert.equal(legacyWrites,0);
   if(width===1440){
    // Ordinary account switch: reload the cabinet with the other signed
    // session, then verify the former owner's private history is gone.
    await setCookie(f.foreignCookie);
    await p.reload();
    await name.waitFor();
    assert.equal(await name.inputValue(),foreignBefore.preferences.display_name);
    assert.equal(await panel.getByText("Добро пожаловать, Stage47 web 1440.",{exact:true}).count(),0);
    assert.equal(await panel.getByText("Контакт со специалистом: 4 из 5",{exact:false}).count(),0);
    assert.equal(prefWrites,1);
    assert.deepEqual((await readForeign()).preferences,foreignBefore.preferences);
   }
   console.log("REAL_SIGNED_WEB_PERSONAL_CONFIRMATION_OK",width);
  }finally{await c.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
const input={booking_id:f.booking,progress_code:"UNSURE",match_satisfaction:4};let posts=0,checkReads=0;
const receipt=await recordConfirmedPersonalCheckIn((path,init)=>readPersonalSessionJSON(session,path,init,()=>true,async(url,settings)=>{
 const res=await fetch(url,settings);
 if(settings.method==="POST"){posts++;assert.equal(res.status,200);throw Error("synthetic replay ACK lost");}
 checkReads++;return res;
}),owner,input);
assert.equal(posts,1);assert.equal(checkReads,1);
const joined=reconcilePersonalCheckIn(older,owner,receipt);
assert.equal(joined.history.find(x=>x.booking_id===f.booking)?.match_satisfaction,4);
assert.equal(joined.history.length,older.history.length);assert.equal(joined.history[0],older.history[0]);
console.log("REAL_SIGNED_NATIVE_PERSONAL_CHECKIN_ACK_ONE_RECORD_OK");
