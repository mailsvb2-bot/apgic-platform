import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {renewExpiredSpecificWaitlist,validEntries,waitlistStatus} from "../../../packages/contracts/src/client-waitlist.ts";
const api=process.env.APGIC_WAITLIST_RENEWAL_ORIGIN,f=JSON.parse(process.env.APGIC_WAITLIST_RENEWAL_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(who)=>async(path,method="GET",body)=>{const r=await fetch(api+path,{method,headers:{Cookie:who.cookie,"Content-Type":"application/json","X-Waitlist-Identity":who.owner},body:body===undefined?undefined:JSON.stringify(body)});if(!r.ok)throw Object.assign(Error("normal request failed"),{status:r.status});return r.json()};
const read=async who=>{const page=await signed(who)("/v1/client/waitlist");assert.ok(validEntries(page,who.owner));assert.equal(page.entries.length,1);assert.equal(page.entries[0].request.id,who.id);return page.entries[0];};
const duration=who=>({days:String(who.days),hours:String(who.hours),minutes:String(who.minutes)});
const confirmed=async who=>{const row=await read(who);assert.equal(waitlistStatus(row),"WAITING");assert.equal(row.hold,undefined);assert.ok(Math.abs(Date.parse(row.request.before)-Date.now()-(who.days*1440+who.hours*60+who.minutes)*60000)<60000);return row;};
const old=await read(f.native);assert.equal(waitlistStatus(old),"EXPIRED");let commands=0;
const result=await renewExpiredSpecificWaitlist(async(path,method,body)=>{if(method==="POST")commands++;return signed(f.native)(path,method,body)},old,duration(f.native),()=>true,f.native.owner);
assert.equal(result.entry.request.id,old.request.id);assert.equal(commands,1);await confirmed(f.native);
console.log("SIGNED_WAITLIST_RENEWAL_NORMAL_NATIVE_CONTRACT_OK");
const port=43650,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43651";
const temp=mkdtempSync(join(tmpdir(),"apg-waitlist-renewal-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u);});
await new Promise(r=>proxy.listen(43651,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const [width,who] of [[390,f.mobile],[1440,f.desktop]]){
  const context=await browser.newContext({viewport:{width,height:900},ignoreHTTPSErrors:true});
  try{const split=who.cookie.indexOf("=");await context.addCookies([{name:who.cookie.slice(0,split),value:who.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();let writes=0,reads=0;
   await page.route("**/v1/client/waitlist",route=>{if(route.request().method()==="POST")writes++;if(route.request().method()==="GET")reads++;return route.continue()});
   await page.goto(tlsBase+"/personal");const panel=page.getByRole("region",{name:"Лист ожидания"});
   await panel.getByText("Срок ожидания истёк.",{exact:true}).waitFor();
   for(const [key,label] of [["days","дней"],["hours","часов"],["minutes","минут"]])await panel.getByRole("textbox",{name:new RegExp("^Новый срок ожидания.*: "+label+"$")}).fill(duration(who)[key]);
   await panel.getByRole("button",{name:/^Возобновить ожидание/}).click();
   await panel.getByRole("status").filter({hasText:"Ожидание возобновлено до"}).waitFor();
   await panel.getByText("Подходящего времени пока нет.",{exact:true}).waitFor();
   assert.equal(await panel.getByRole("button",{name:/^Возобновить ожидание/}).count(),0);
   assert.equal(writes,1);assert.ok(reads>=2);await confirmed(who);
   console.log("REAL_WEB_WAITLIST_RENEWAL_NORMAL_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
