import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {saveWaitlistPreference,withdrawWaitlistPreference,specificWaitlistPreference,validEntries} from "../../../packages/contracts/src/client-waitlist.ts";
const api=process.env.APGIC_WAITLIST_RECOVERY_ORIGIN,f=JSON.parse(process.env.APGIC_WAITLIST_RECOVERY_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(cookie,identity)=>async(path,method="GET",body)=>{const r=await fetch(api+path,{method,headers:{Cookie:cookie,"Content-Type":"application/json","X-Waitlist-Identity":identity},body:body===undefined?undefined:JSON.stringify(body)});if(!r.ok)throw Object.assign(Error("denied"),{status:r.status});return r.status===204?null:r.json()};
const owner=signed(f.owner,f.ownerID),foreign=signed(f.foreign,f.foreignID);let writes=0;
const lose=async(path,method,body)=>{const result=await owner(path,method,body);if(method==="POST"||method==="DELETE"){writes++;throw Error("synthetic lost ACK")};return result};
const first=await saveWaitlistPreference(lose,specificWaitlistPreference(f.intent,f.specialist,{days:"0",hours:"3",minutes:"17"}),()=>true,f.ownerID);
const changed=await saveWaitlistPreference(lose,specificWaitlistPreference(f.intent,f.specialist,{days:"11",hours:"4",minutes:"23"}),()=>true,f.ownerID);
assert.equal(first.entry.request.id,changed.entry.request.id);assert.notEqual(first.entry.request.before,changed.entry.request.before);assert.equal(changed.entries.length,1);
assert.equal((await foreign("/v1/client/waitlist")).entries.length,0);
assert.equal((await withdrawWaitlistPreference(lose,changed.entry.request.id,()=>true,f.ownerID)).length,0);assert.equal(writes,3);
console.log("REAL_SIGNED_NATIVE_WAITLIST_JOIN_UPDATE_WITHDRAW_LOST_ACK_OK");
const port=43394,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43395";
const temp=mkdtempSync(join(tmpdir(),"apg-waitlist-recovery-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u);});
await new Promise(r=>proxy.listen(43395,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);};
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(f.owner);
   const page=await context.newPage();await page.goto(tlsBase+"/personal");const panel=page.getByRole("region",{name:"Лист ожидания"});
   let posts=0,deletes=0;
   await page.route("**/v1/client/waitlist",async route=>{if(route.request().method()==="POST"){posts++;await route.fetch();await route.abort()}else await route.continue()});
   await panel.getByRole("button",{name:/^Найти более раннюю консультацию/}).click();
   await panel.getByRole("heading",{name:"Более ранняя консультация"}).waitFor();
   const value=await owner("/v1/client/waitlist");assert.equal(validEntries(value,f.ownerID),true);assert.equal(value.entries.length,1);assert.equal(value.entries[0].request.booking_id,f.booking);assert.equal(posts,1);
   const path="**/v1/client/waitlist/"+value.entries[0].request.id;
   await page.route(path,async route=>{if(route.request().method()==="DELETE"){deletes++;await route.fetch();await route.abort()}else await route.continue()});
   await panel.getByRole("button",{name:/^Прекратить ожидание/}).click();await panel.getByText("Нет запросов ожидания.",{exact:true}).waitFor();assert.equal((await owner("/v1/client/waitlist")).entries.length,0);assert.equal(deletes,1);assert.equal(posts,1);
   await setCookie(f.foreign);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await panel.getByText("Нет запросов ожидания.",{exact:true}).waitFor();assert.equal(await panel.getByRole("button",{name:/^Найти более раннюю консультацию/}).count(),0);
   console.log("REAL_SIGNED_WEB_WAITLIST_JOIN_WITHDRAW_LOST_ACK_OK",viewport.width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
