// Optional local end-to-end harness for the isolated signed PostgreSQL fixture.
// Invoked only by TestSignedStoreSubscriptionWebhookNoticeJourney with explicit
// APGIC_RUN_STORE_NOTICE_BROWSER=1, never against a deployed API.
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
const api=process.env.APGIC_STORE_NOTICE_TEST_ORIGIN;
const buyers=JSON.parse(process.env.APGIC_STORE_NOTICE_TEST_BUYERS||"[]");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
assert.equal(buyers.length,2);
const port=43368,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43369";
const temp=mkdtempSync(join(tmpdir(),"apg-store-notice-tls-"));
const cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{
 const upstream=request(base+req.url,{method:req.method,headers:req.headers},result=>{res.writeHead(result.statusCode??502,result.headers);result.pipe(res)});
 upstream.on("error",()=>{res.writeHead(502);res.end()});req.pipe(upstream);
});
await new Promise(resolve=>proxy.listen(43369,"127.0.0.1",resolve));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try {
 let ready=false;
 for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready,"Next production application did not start");
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const [index,buyer] of buyers.entries()){
   const native=await readNativeEntitlementHistory({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,"subscriptions","",()=>true);
   assert.equal(native.kind,"subscriptions");
   assert.equal(native.page.identity_id,buyer.identity);
   if(index===0){
    assert.equal(native.page.items.length,1);
    const item=native.page.items[0];
    assert.equal(item.access_state,"REVOKED");
    assert.equal(item.access_allowed,false);
    assert.equal(item.lifecycle_notice?.purpose,"STORE_SUBSCRIPTION_REVOKED");
    assert.equal(item.lifecycle_notice?.state,"TRANSPORT_NOT_CONFIGURED");
    assert.equal(item.management.management_target,"https://apps.apple.com/account/subscriptions");
    assert.equal(item.period_end_known,false);
    assert.deepEqual(item.observation_history?.items.map(event=>[event.state_after,event.current]),[["REVOKED",true],["EXPIRED",false],["HOLD",false],["GRACE",false]]);
    assert.equal(item.observation_history.truncated,false);
   }else assert.equal(native.page.items.length,0);
   for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
     const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
     try{
       const split=buyer.cookie.indexOf("=");
       await context.addCookies([{name:buyer.cookie.slice(0,split),value:buyer.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
       const page=await context.newPage();
       await page.goto(tlsBase+"/personal");
       const panel=page.getByRole("region",{name:"Подписки в магазинах приложений"});
       await panel.getByRole("button",{name:"Проверить подписки"}).click();
       if(index===0){
        await panel.getByText("Право отозвано. Право по подписке: не действует.").waitFor();
        await panel.getByText("Изменение подписки зафиксировано в APGIC. Внешнее уведомление не отправлено: доставка ещё не настроена.").waitFor();
        await panel.getByText("Срок окончания: неизвестен.").waitFor();
        const history=panel.getByLabel("История подтверждённых наблюдений подписки");
        assert.equal(await history.locator("ol > li").count(),4);
        await history.getByText(/Льготный период.*историческое наблюдение/).waitFor();
        await history.getByText(/Право отозвано.*текущее подтверждённое наблюдение/).waitFor();
        await panel.getByText(/APGIC не подтверждает возврат или новое списание/).waitFor();
        const management=panel.getByRole("button",{name:"Управлять подпиской в магазине"});
        await management.waitFor();
        assert.equal(await panel.locator("a[href*='apps.apple.com']").count(),0);
        const external=[];
        await page.route("**/*",r=>{
          if(new URL(r.request().url()).hostname==="127.0.0.1")return r.continue();
          external.push(r.request().url());
          return r.abort();
        });
        const attempted=page.waitForEvent("requestfailed",r=>r.url()==="https://apps.apple.com/account/subscriptions");
        await management.click();
        await attempted;
        assert.deepEqual(external,["https://apps.apple.com/account/subscriptions"]);
       }else{
        await panel.getByText("Нет подтверждённых записей о подписках на этой странице.").waitFor();
        assert.equal(await panel.getByRole("button",{name:"Управлять подпиской в магазине"}).count(),0);
        assert.equal(await panel.getByLabel("История подтверждённых наблюдений подписки").count(),0);
       }
       console.log("REAL_WEB_STORE_NOTICE_OK",index,viewport.width);
     }finally{await context.close()}
   }
   console.log("REAL_NATIVE_STORE_NOTICE_OK",index);
 }
 }finally{await browser.close()}
}finally {web.kill("SIGTERM");if(web.exitCode===null)await new Promise(resolve=>web.once("exit",resolve));await new Promise(resolve=>proxy.close(resolve));rmSync(temp,{recursive:true,force:true})}
