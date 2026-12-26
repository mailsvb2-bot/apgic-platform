import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readNativeCoursePurchases} from "../../mobile/src/mobile-academy-purchase.ts";
import {academyBankNoticeLabels,academyBankNoticeDeliveryLabel} from "../../../packages/contracts/src/academy-bank-purchase.ts";
const api=process.env.APGIC_ACADEMY_NOTICE_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_ACADEMY_NOTICE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=cookie=>readNativeCoursePurchases(async(path,method)=>{
 assert.equal(method,"GET");const res=await fetch(api+path,{method,headers:{Cookie:cookie},cache:"no-store"});
 assert.equal(res.status,200);return await res.json();
});
const first=await native(fixture.owner);
assert.equal(first.identity_id,fixture.ownerID);assert.equal(first.orders.length,1);assert.equal(first.orders[0].order_id,fixture.order);
assert.equal(first.orders[0].notices.length,4);assert.equal(first.orders[0].next_action,"REFUNDED");
assert.ok(first.orders[0].notices.every(n=>n.delivery_state==="TRANSPORT_NOT_CONFIGURED"));
assert.equal((await native(fixture.foreign)).orders.length,0);
console.log("REAL_SIGNED_NATIVE_ACADEMY_ORDER_NOTICE_OK");
const port=43395,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43396";
const temp=mkdtempSync(join(tmpdir(),"apg-academy-notice-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43396,"127.0.0.1",r));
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
   await setCookie(fixture.owner);const page=await context.newPage();
   await page.route("**/v1/academy/bank/orders**",route=>{assert.equal(route.request().method(),"GET");return route.continue()});
   await page.goto(tlsBase+"/personal");
   const panel=page.getByRole("region",{name:"Мои покупки курсов"});
   await panel.getByText(fixture.courseTitle,{exact:true}).waitFor();
   await panel.getByText("Уведомления по покупке (4)",{exact:true}).click();
   for(const label of Object.values(academyBankNoticeLabels))await panel.getByText(label,{exact:true}).waitFor();
   assert.equal(await panel.getByText(academyBankNoticeDeliveryLabel,{exact:true}).count(),4);
   assert.equal(await panel.getByText("Уведомление доставлено",{exact:false}).count(),0);
   await context.clearCookies();await setCookie(fixture.foreign);
   await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
   await panel.getByText(fixture.courseTitle,{exact:true}).waitFor({state:"detached"});
   assert.equal(await page.getByText(academyBankNoticeDeliveryLabel,{exact:true}).count(),0);
   console.log("REAL_SIGNED_WEB_ACADEMY_ORDER_NOTICE_OK",viewport.width);
  }finally{await context.close()}
 }
 }finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
