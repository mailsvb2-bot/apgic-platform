import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readReservations,withdrawReservation} from "../../../packages/contracts/src/reservation-withdrawal.ts";
import {readPersonalSessionJSON} from "../../mobile/src/client-personal-session.ts";
const api=process.env.APGIC_RESERVATION_TEST_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_RESERVATION_TEST_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=cookie=>(path,init)=>readPersonalSessionJSON({baseURL:api,sessionCookie:cookie},path,init??{},()=>true);
const before=(await readReservations(native(fixture.owner),fixture.hold))[0];assert.equal(before.can_withdraw,true);assert.equal(before.booking_materialized,false);
await assert.rejects(readReservations(native(fixture.foreign),fixture.hold),/RESERVATION_DENIED/);
console.log("REAL_NATIVE_HOLD_DISCOVERY_OK");
const port=43373,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43374";
const temp=mkdtempSync(join(tmpdir(),"apg-reservation-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43374,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);const page=await context.newPage();await page.goto(tlsBase+"/personal");
   const panel=page.getByRole("region",{name:"Управление резервом консультации"});
   await panel.getByRole("button",{name:"Проверить резервы"}).click();
   if(viewport.width===1440){
    await panel.getByText("Неоплаченный резерв можно снять без финансовой операции.",{exact:true}).waitFor();
    await panel.getByRole("button",{name:"Снять неоплаченный резерв"}).click();
   }
   await panel.getByText("Резерв снят. Этот раздел не подтверждает возврат.",{exact:true}).waitFor();
   assert.equal(await panel.getByRole("button",{name:"Снять неоплаченный резерв"}).count(),0);
   await page.goto(tlsBase+"/bookings/"+fixture.booking);
   await page.getByText("Запись отменена",{exact:true}).waitFor();
   assert.equal(await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),0);
   console.log("REAL_WEB_RESERVATION_WITHDRAWAL_OK",viewport.width);
  }finally{await context.close()}
 }
 }finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
const result=await withdrawReservation(native(fixture.owner),before);
assert.equal(result.state,"CANCELLED");assert.equal(result.can_withdraw,false);assert.equal(result.booking_materialized,false);
console.log("REAL_NATIVE_WITHDRAWAL_REPLAY_OK");
