// Isolated real PostgreSQL signed API fixture only; no provider network call.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readNativeConsultationCheckoutReadiness} from "../../mobile/src/native-consultation-checkout-readiness.ts";
const api=process.env.APGIC_CHECKOUT_READINESS_ORIGIN;
const actors=JSON.parse(process.env.APGIC_CHECKOUT_READINESS_ACTORS||"[]");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);assert.equal(actors.length,3);
const port=43369,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43370";
const temp=mkdtempSync(join(tmpdir(),"apg-checkout-readiness-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43370,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/specialist")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const actor of actors){
  if(actor.kind!=="admin"){
   const page=await readNativeConsultationCheckoutReadiness({baseURL:api,sessionCookie:actor.cookie},actor.identity,"",()=>true);
   assert.equal(page.identity_id,actor.identity);assert.equal(page.items.length,1);assert.equal(page.items[0].offer_id,actor.offer);
   assert.equal(page.items[0].checkout_state,actor.kind==="ready"?"CONFIGURATION_READY":"BLOCKED");
   assert.equal(page.items[0].binding_state,actor.kind==="ready"?"APPROVED":"MISSING");assert.equal(page.items[0].payout_state,"NOT_CONFIRMED");
   console.log("REAL_NATIVE_CONSULTATION_CHECKOUT_READINESS_OK",actor.kind);
  }
  for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
   const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
   try{
    const split=actor.cookie.indexOf("=");await context.addCookies([{name:actor.cookie.slice(0,split),value:actor.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
    const page=await context.newPage();await page.goto(tlsBase+(actor.kind==="admin"?"/admin":"/specialist"));
    if(actor.kind==="admin")await page.getByRole("button",{name:"Мониторинг",exact:false}).first().click();
    else await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Услуги и цены",exact:false}).click();
    const label=actor.kind==="admin"?"Готовность оплаты консультаций (администратор)":"Готовность оплаты консультаций";
    const panel=page.getByRole("region",{name:label});
    await panel.getByRole("button",{name:"Проверить готовность оплаты"}).click();
    if(actor.kind==="ready"||actor.kind==="admin"){
     await panel.getByText("Локальная готовность оплаты подтверждена; конкретный заказ, слот и банковский ответ проверяются отдельно.",{exact:true}).first().waitFor();
     await panel.getByText("Готовность банковских выплат этим экраном не подтверждается. История расчётов проверяется отдельно.",{exact:true}).first().waitFor();
    }else{
     await panel.getByText("Банковская привязка продавца не утверждена. Нужна настройка администратором.",{exact:true}).waitFor();
     assert.equal(await panel.getByText("Локальная готовность оплаты подтверждена;",{exact:false}).count(),0);
    }
    assert.equal(await panel.getByRole("button",{name:"Подключить банк",exact:false}).count(),0);
    console.log("REAL_WEB_CONSULTATION_CHECKOUT_READINESS_OK",actor.kind,viewport.width);
   }finally{await context.close()}
  }
 }
 }finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
