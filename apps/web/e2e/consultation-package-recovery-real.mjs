// Actual signed isolated PostgreSQL fixture only; no external provider or payment.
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
import {consultationPackageReadback,consultationPackagePagePath,consultationPackageOfferPrepared,consultationPackageVisiblePreparations,consultationPackagePath} from "../../../packages/contracts/src/consultation-package.ts";
const api=process.env.APGIC_PACKAGE_RECOVERY_ORIGIN,fixture=JSON.parse(process.env.APGIC_PACKAGE_RECOVERY_FIXTURE||"null");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);assert.ok(fixture);
const {buyer,foreign,active,product}=fixture;
const native={baseURL:api,sessionCookie:buyer.cookie},headers={"X-Checkout-Identity":buyer.identity};
const read=async(page)=>{const r=await readPersonalSessionJSON(native,consultationPackagePagePath(page),{headers},()=>true);return consultationPackageReadback(r.status,r.value,buyer.identity);};
const first=await read({});assert.equal(first.offers.length,50);assert.equal(first.preparations.length,50);assert.ok(first.next_offer_cursor&&first.next_preparation_cursor);assert.ok(!consultationPackageVisiblePreparations(first).some(p=>p.id===active));
const older=await read({offer:first.next_offer_cursor,preparation:first.next_preparation_cursor});assert.equal(older.preparations.length,3);assert.ok(consultationPackageOfferPrepared(older,product));assert.equal(consultationPackageVisiblePreparations(older).find(p=>p.id===active).state,"STALE_TERMS");assert.equal(consultationPackageVisiblePreparations(older).filter(p=>p.id===active).length,1);
const denied=await readPersonalSessionJSON({baseURL:api,sessionCookie:foreign.cookie},consultationPackagePath,{headers},()=>true);assert.equal(denied.status,403);
console.log("REAL_NATIVE_PACKAGE_HISTORY_AND_CURRENT_OWNER_OK");
const port=43393,base=`http://127.0.0.1:${port}`,tlsBase="https://127.0.0.1:43394";
const temp=mkdtempSync(join(tmpdir(),"apg-package-recovery-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const upstream=request(base+req.url,{method:req.method,headers:req.headers},result=>{res.writeHead(result.statusCode??502,result.headers);result.pipe(res)});upstream.on("error",()=>{res.writeHead(502);res.end()});req.pipe(upstream);});
await new Promise(resolve=>proxy.listen(43394,"127.0.0.1",resolve));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250));}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 const install=async(context,cookie)=>{const split=cookie.indexOf("=");await context.clearCookies();await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);};
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});try{
   await install(context,buyer.cookie);const page=await context.newPage();await page.goto(tlsBase+"/personal");const panel=page.getByRole("region",{name:"Пакеты консультаций",exact:true});await panel.getByRole("button",{name:"Проверить пакеты консультаций"}).click();
   await panel.getByRole("button",{name:"Следующие предложения"}).waitFor();await panel.getByRole("button",{name:"Более ранняя подготовка"}).waitFor();
   assert.equal(await panel.getByRole("button",{name:"Отменить подготовку: Five consultation package"}).count(),0);
   await panel.getByRole("button",{name:"Следующие предложения"}).click();const cancel=panel.getByRole("button",{name:"Отменить подготовку: Five consultation package"});await cancel.waitFor();assert.equal(await panel.getByRole("button",{name:"Подготовить без оплаты: Five consultation package"}).isDisabled(),true);
   await panel.getByRole("button",{name:"Более ранняя подготовка"}).click();await panel.getByRole("button",{name:"Последняя подготовка"}).waitFor();assert.equal(await cancel.count(),1);
   await panel.getByText(/Условия изменились; исходная цена сохранена/).waitFor();
   if(viewport.width===1440){
    const mutationURL=tlsBase+consultationPackagePath+"/preparations/"+active;
    for(const antiOriginHeaders of [{Origin:"https://foreign.invalid"},{"Sec-Fetch-Site":"same-origin"}]){
     const reply=await context.request.delete(mutationURL,{headers:{...antiOriginHeaders,"X-Checkout-Identity":buyer.identity,"X-APGIC-Request":"consultation-package-v1"}});assert.equal(reply.status(),403);assert.equal((await reply.json()).code,"CONSULTATION_PACKAGE_DENIED");
    }
    assert.equal((await read({offer:first.next_offer_cursor})).current_preparations.find(p=>p.id===active).state,"STALE_TERMS");console.log("REAL_WEB_PACKAGE_FOREIGN_AND_MISSING_ORIGIN_DENIED_OK");
    // Account cookie changes without the client event. The request keeps the
    // old expected identity and must fail closed even before client readback.
    await install(context,foreign.cookie);await page.route(`**${consultationPackagePath}/preparations/${active}`,async route=>{assert.equal(route.request().headers()["x-checkout-identity"],buyer.identity);const reply=await route.fetch();assert.equal(reply.status(),403);await route.fulfill({response:reply});});
    await cancel.click();await page.getByText("Нет подтверждённой сессии",{exact:false}).first().waitFor();assert.equal(await panel.count(),0);
    console.log("REAL_WEB_PACKAGE_COOKIE_SWITCH_DENIED_OK",viewport.width);
   }else{
    // Verified cancel can lose its response; exact current offer readback and
    // older history still converge without repeated payment or reservation.
    let writes=0;await page.route(`**${consultationPackagePath}/preparations/${active}`,async route=>{assert.equal(route.request().method(),"DELETE");assert.equal(route.request().headers()["x-checkout-identity"],buyer.identity);const reply=await route.fetch();assert.equal(reply.status(),200);writes++;await route.abort("connectionreset");});
    await cancel.click();await panel.getByRole("button",{name:"Подготовить без оплаты: Five consultation package"}).waitFor();await page.waitForFunction(()=>[...document.querySelectorAll('button')].some(b=>b.textContent==="Подготовить без оплаты: Five consultation package"&&!b.disabled));assert.equal(await cancel.count(),0);assert.equal(writes,1);
    console.log("REAL_WEB_PACKAGE_LOST_CANCEL_ACK_RECOVERED_OK",viewport.width);
    // Origin-less signed native calls remain legal through the same public
    // proxy. Replay cancellation is a readback, not a second operation.
    const replay=await context.request.delete(tlsBase+consultationPackagePath+"/preparations/"+active,{headers:{"X-Checkout-Identity":buyer.identity,"X-APGIC-Request":"consultation-package-v1"}});assert.equal(replay.status(),200);assert.equal((await replay.json()).state,"CANCELLED");
    // Real same-origin browser preparation of current terms after recovery.
    const response=page.waitForResponse(r=>r.request().method()==="POST"&&r.url().endsWith(`/consultation-packages/${product}/preparation`));await panel.getByRole("button",{name:"Подготовить без оплаты: Five consultation package"}).click();const posted=await response;assert.equal(posted.status(),201);const returned=await posted.json();assert.equal(returned.order_created,false);assert.equal(returned.service_access,false);await panel.getByRole("button",{name:"Отменить подготовку: Five consultation package"}).waitFor();console.log("REAL_WEB_PACKAGE_SAME_ORIGIN_PREPARE_OK");
   }
   console.log("REAL_WEB_PACKAGE_RECOVERY_OK",viewport.width);
  }finally{await context.close();}
 }
 const ownerContext=await browser.newContext({ignoreHTTPSErrors:true});try{
  await install(ownerContext,fixture.owner.cookie);const target=tlsBase+fixture.organization_path;
  const configured=await ownerContext.request.post(target,{headers:{Origin:tlsBase,"Sec-Fetch-Site":"same-origin","X-Checkout-Identity":fixture.owner.identity,"X-APGIC-Request":"consultation-package-v1","Idempotency-Key":"synthetic-package-browser-configuration"},data:fixture.configuration});assert.equal(configured.status(),201);const saved=await configured.json();assert.equal(saved.revision,2);assert.equal(saved.amount_minor,950000);const readback=await ownerContext.request.get(target,{headers:{"X-Checkout-Identity":fixture.owner.identity}});assert.equal(readback.status(),200);assert.equal((await readback.json()).terms.id,saved.id);console.log("REAL_WEB_PACKAGE_SAME_ORIGIN_CONFIGURE_OK");
 }finally{await ownerContext.close();}
 }finally{await browser.close();}
}finally{web.kill("SIGTERM");await new Promise(resolve=>proxy.close(resolve));rmSync(temp,{recursive:true,force:true});}
