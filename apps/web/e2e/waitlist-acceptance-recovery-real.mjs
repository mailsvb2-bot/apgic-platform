import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {confirmSpecificWaitlistHold,validEntries,withdrawWaitlistPreference} from "../../../packages/contracts/src/client-waitlist.ts";
import {readReservations,withdrawReservation} from "../../../packages/contracts/src/reservation-withdrawal.ts";
const api=process.env.APGIC_WAITLIST_ACCEPTANCE_ORIGIN,f=JSON.parse(process.env.APGIC_WAITLIST_ACCEPTANCE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(actor,expect=actor.ownerID)=>async(path,method="GET",body)=>{
 const response=await fetch(api+path,{method,headers:{Cookie:actor.cookie,"Content-Type":"application/json","X-Waitlist-Identity":expect},body:body===undefined?undefined:JSON.stringify(body)});
 if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.status===204?null:response.json();
};
const reservationRequest=actor=>async(path,init)=>{const response=await fetch(api+path,{...init,headers:{...init?.headers,Cookie:actor.cookie,"X-Reservation-Identity":actor.ownerID}});return {ok:response.ok,status:response.status,value:response.ok?await response.json():null}};
const native=signed(f.native),before=await native("/v1/client/waitlist");
assert.ok(validEntries(before,f.native.ownerID));assert.ok(before.entries.find(e=>e.request.id===f.native.wait).candidates.some(c=>c.slot.id===f.native.slot));
let writes=0,reads=0;
const lose=async(path,method,body)=>{const result=await native(path,method,body);if(method==="POST"){writes++;assert.equal(result.slot_id,f.native.slot);throw Error("synthetic lost accept acknowledgement")}reads++;return result};
const recovered=await confirmSpecificWaitlistHold(lose,f.native.wait,f.native.slot,()=>true,f.native.ownerID);
assert.equal(recovered.hold.slot_id,f.native.slot);assert.equal(recovered.hold.booking_state,"HELD");assert.equal(writes,1);assert.equal(reads,1);
const [reserved]=await readReservations(reservationRequest(f.native),recovered.hold.id,f.native.ownerID);
assert.equal(reserved.can_withdraw,true);const cancelled=await withdrawReservation(reservationRequest(f.native),reserved);assert.equal(cancelled.state,"CANCELLED");
await withdrawWaitlistPreference(native,f.native.wait,()=>true,f.native.ownerID);
assert.equal((await native("/v1/client/waitlist")).entries.length,0);
console.log("REAL_SIGNED_NATIVE_WAITLIST_ACCEPT_CANCEL_LOST_ACK_OK");
if(process.env.APGIC_RUN_WAITLIST_ACCEPTANCE_BROWSER!=="1")process.exit(0);
const port=43447,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43448";
const temp=mkdtempSync(join(tmpdir(),"apg-waitlist-acceptance-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43448,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const [width,actor] of [[390,f.mobile],[1440,f.desktop]]){
  const c=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{const split=actor.cookie.indexOf("=");await c.addCookies([{name:actor.cookie.slice(0,split),value:actor.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const p=await c.newPage(),read=signed(actor);const snapshot=await read("/v1/client/waitlist");
   const selected=snapshot.entries.find(e=>e.request.id===actor.wait)?.candidates.findIndex(c=>c.slot.id===actor.slot);
   assert.ok(Number.isInteger(selected)&&selected>=0);
   await p.goto(tlsBase+"/personal");const panel=p.getByRole("region",{name:"Лист ожидания"});
   let posts=0,ownedHold;
   await p.route("**/v1/client/waitlist/"+actor.wait+"/accept",async route=>{
    posts++;assert.deepEqual(route.request().postDataJSON(),{slot_id:actor.slot});
    const result=await route.fetch();assert.equal(result.status(),201);ownedHold=await result.json();await route.abort("failed");
   });
   await panel.getByRole("button",{name:/^Принять время/}).nth(selected).click();
   await p.getByRole("region",{name:"Восстановленная запись"}).getByText(/статус HELD/).waitFor();
   assert.equal(posts,1);assert.ok(ownedHold);
   assert.equal(await p.evaluate(()=>sessionStorage.getItem("apgic:current-hold-id")),ownedHold.id);
   const withdrawing=p.getByRole("region",{name:"Восстановленная запись"}).getByRole("region",{name:"Управление резервом консультации"});
   await withdrawing.getByRole("button",{name:"Проверить резервы"}).click();
   const withdrawn=p.waitForResponse(r=>r.request().method()==="POST"&&r.url().includes("/reservations/")&&r.url().endsWith("/withdrawal"));
   await withdrawing.getByRole("button",{name:"Снять неоплаченный резерв"}).click();assert.ok((await withdrawn).ok());
   const [terminal]=await readReservations(reservationRequest(actor),ownedHold.id,actor.ownerID);assert.equal(terminal.state,"CANCELLED");
   await p.goto(tlsBase+"/personal");
   await panel.getByRole("button",{name:/^Прекратить ожидание/}).click();
   await panel.getByText("Нет запросов ожидания.",{exact:true}).waitFor();assert.equal((await read("/v1/client/waitlist")).entries.length,0);assert.equal(posts,1);
   console.log("REAL_WEB_WAITLIST_ACCEPT_CANCEL_LOST_ACK_OK",width);
  }finally{await c.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
