import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readOwnedOrderForBooking} from "../../mobile/src/mobile-booking-client.ts";
import {matchesConsultationResumeOption} from "../../../packages/contracts/src/consultation-checkout-resume.ts";
const api=process.env.APGIC_CHECKOUT_RESUME_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_CHECKOUT_RESUME_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=await readOwnedOrderForBooking({baseURL:api,sessionCookie:fixture.owner},fixture.booking);
assert.equal(native.payment_attempt_state,"CREATED");assert.equal(native.order_id,fixture.order);
const read=async()=>fetch(api+"/v1/slot-holds/"+fixture.hold+"/checkout-options",{headers:{Cookie:fixture.owner},cache:"no-store"});
const listed=await (await read()).json();
assert.equal(listed.options.length,1);
assert.ok(matchesConsultationResumeOption({id:fixture.hold,booking_id:fixture.booking,booking_state:"PENDING_PAYMENT",expires_at:fixture.expires},native,listed.options[0]));
await assert.rejects(readOwnedOrderForBooking({baseURL:api,sessionCookie:fixture.foreign},fixture.booking));
console.log("SIGNED_NATIVE_CHECKOUT_RESUME_OK");
const port=43915,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43916";
const temp=mkdtempSync(join(tmpdir(),"apg-checkout-resume-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43916,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try {
  for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
   const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
   try{
    const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
    await setCookie(fixture.owner);const page=await context.newPage();await page.goto(tlsBase+"/personal");
    const panel=page.getByRole("region",{name:"Управление резервом консультации"});
    await panel.getByRole("button",{name:"Проверить резервы"}).click();
    await panel.getByRole("link",{name:"Проверить и продолжить оформление"}).click();
    await page.getByRole("button",{name:"Продолжить оформление и оплату"}).click();
    await page.getByRole("button",{name:"Продолжить ранее начатую оплату"}).waitFor();
    assert.ok(await page.getByText("Заказ "+fixture.order+".",{exact:false}).count());
    // Never initiate actual bank action in browser; the isolated signed API
    // exercises the one-shot PSP handoff deterministically afterwards.
    await page.goto(tlsBase+"/bookings/"+fixture.booking);
    await page.getByRole("link",{name:"Проверить и продолжить ранее начатую оплату"}).waitFor();
    await context.clearCookies();await setCookie(fixture.foreign);
    await page.goto(tlsBase+"/?resume_hold="+fixture.hold);
    await page.getByText("Предыдущая запись недоступна для этой сессии.",{exact:false}).waitFor();
    assert.equal(await page.getByRole("button",{name:"Продолжить ранее начатую оплату"}).count(),0);
    console.log("SIGNED_WEB_CHECKOUT_RESUME_OK",viewport.width);
   }finally{await context.close()}
  }
 }finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
