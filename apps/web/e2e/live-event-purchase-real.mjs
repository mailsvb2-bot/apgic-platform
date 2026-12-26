// Optional local end-to-end harness for the isolated signed PostgreSQL fixture.
// Invoked only by TestVerifiedLiveEventCaptureAndLateRefundPostgres with explicit
// APGIC_RUN_LIVE_PURCHASE_BROWSER=1, never against a deployed API.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readNativeEntitlementHistory} from "../../mobile/src/native-purchased-entitlements.ts";
const api=process.env.APGIC_LIVE_HISTORY_TEST_ORIGIN;
const buyers=JSON.parse(process.env.APGIC_LIVE_HISTORY_TEST_BUYERS||"[]");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
assert.equal(buyers.length,3);
const port=43365,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43366";
const temp=mkdtempSync(join(tmpdir(),"apg-live-history-tls-"));
const cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{
 const upstream=request(base+req.url,{method:req.method,headers:req.headers},result=>{res.writeHead(result.statusCode??502,result.headers);result.pipe(res)});
 upstream.on("error",()=>{res.writeHead(502);res.end()});req.pipe(upstream);
});
await new Promise(resolve=>proxy.listen(43366,"127.0.0.1",resolve));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try {
 let ready=false;
 for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready,"Next production application did not start");
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const [index,buyer] of buyers.entries()){
   const native=await readNativeEntitlementHistory({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,"live-event-purchases","",()=>true);
   assert.equal(native.kind,"live-event-purchases");
   assert.equal(native.page.identity_id,buyer.identity);
   const item=native.page.items.find(x=>x.id===buyer.hold);
   if(index===0){assert.equal(item?.payment_verified,true);assert.equal(item?.registration_state,"REGISTERED");assert.equal(item?.price_minor,52000)}
   if(index===1){assert.equal(item?.refund_status,"SUCCEEDED");assert.equal(item?.payment_verified,false)}
   if(index===2)assert.equal(native.page.items.length,0);
   for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
     const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
     try{
       const split=buyer.cookie.indexOf("=");
       await context.addCookies([{name:buyer.cookie.slice(0,split),value:buyer.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
       const page=await context.newPage();
       await page.goto(tlsBase+"/personal");
       const panel=page.getByRole("region",{name:"Мои платные мероприятия"});
       await panel.getByRole("button",{name:"Проверить мероприятия"}).click();
       if(index===0){
        await panel.getByText("Подтверждена оплата и регистрация. Возможность входа проверяется отдельно.").waitFor();
        const link=panel.getByRole("link",{name:"Открыть мероприятие"}).first();
        assert.equal(await link.getAttribute("href"),"/live-events/"+buyer.event);
        await link.click();
        await page.getByText("Подтверждена оплата и регистрация.",{exact:true}).waitFor();
        assert.equal(await page.getByRole("button",{name:"Отменить регистрацию"}).count(),0);
        assert.equal(await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),1);
       }
       if(index===1){
        await panel.getByText("Возврат подтверждён банком.").waitFor();
        await panel.getByRole("link",{name:"Открыть мероприятие"}).click();
        await page.getByText("Возврат по этому резерву подтверждён банком.").waitFor();
        assert.equal(await page.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),0);
       }
       if(index===2)await panel.getByText("Нет платных резервов на этой странице.").waitFor();
       console.log("REAL_WEB_HISTORY_OK",index,viewport.width);
     }finally{await context.close()}
   }
   console.log("REAL_NATIVE_HISTORY_OK",index);
 }
 }finally{await browser.close()}
}finally {web.kill("SIGTERM");if(web.exitCode===null)await new Promise(resolve=>web.once("exit",resolve));await new Promise(resolve=>proxy.close(resolve));rmSync(temp,{recursive:true,force:true})}
