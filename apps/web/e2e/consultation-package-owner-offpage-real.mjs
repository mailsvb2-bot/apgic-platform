// Actual signed isolated PostgreSQL fixture; no real checkout or provider.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
const api=process.env.APGIC_PACKAGE_RECOVERY_ORIGIN,fixture=JSON.parse(process.env.APGIC_PACKAGE_OWNER_FIXTURE||"null");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);assert.ok(fixture);
const port=43571,base=`http://127.0.0.1:${port}`,tlsBase="https://127.0.0.1:43572";
const temp=mkdtempSync(join(tmpdir(),"apg-package-owner-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const upstream=request(base+req.url,{method:req.method,headers:req.headers},result=>{res.writeHead(result.statusCode??502,result.headers);result.pipe(res)});upstream.on("error",()=>{res.writeHead(502);res.end()});req.pipe(upstream);});
await new Promise(resolve=>proxy.listen(43572,"127.0.0.1",resolve));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/organization")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250));}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});try{
   const split=fixture.cookie.indexOf("=");await context.addCookies([{name:fixture.cookie.slice(0,split),value:fixture.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   const page=await context.newPage();const writes=[];
   page.on("request",r=>{if(r.method()!=="GET"&&new URL(r.url()).pathname.startsWith("/v1/"))writes.push([r.method(),new URL(r.url()).pathname]);});
   await page.goto(tlsBase+"/organization");await page.getByLabel("Текущая организация").selectOption({label:fixture.organization});
   const panel=page.locator("li").filter({has:page.getByText(fixture.product,{exact:true})}).getByRole("region",{name:"Условия пакета консультаций",exact:true});
   await panel.getByRole("button",{name:"Настроить пакет консультаций"}).click();
   const select=panel.getByLabel("Подтверждённая консультация"),was=viewport.width===1440?fixture.chosen:fixture.other,target=viewport.width===1440?fixture.other:fixture.chosen;
   await select.waitFor();assert.equal(await select.inputValue(),was);assert.equal(await select.locator(`option[value="${target}"]`).count(),0);
   await panel.getByRole("button",{name:"Следующие консультации"}).click();
   await select.locator(`option[value="${target}"]`).waitFor({state:"attached"});await select.selectOption(target);
   let posts=0,receipt;
   await page.route("**"+fixture.path,async route=>{
    if(route.request().method()!=="POST")return route.continue();
    assert.equal(route.request().postDataJSON().specialist_offer_id,target);const response=await route.fetch();assert.equal(response.status(),201);receipt=await response.json();posts++;
    if(viewport.width===1440)return route.abort("connectionreset");
    return route.fulfill({response});
   });
   await panel.getByRole("button",{name:"Сохранить условия без запуска продаж"}).click();await panel.getByRole("status").filter({hasText:`Версия ${viewport.width===1440?2:3}`}).waitFor();assert.equal(posts,1);
   const readback=await context.request.get(tlsBase+fixture.path,{headers:{"X-Checkout-Identity":fixture.identity}});assert.equal(readback.status(),200);
   const configured=await readback.json();assert.equal(configured.terms.id,receipt.id);assert.equal(configured.configured_offer.id,target);assert.equal(await select.inputValue(),target);assert.equal(configured.checkout_state,"BLOCKED_CAPTURE_ALLOCATION_UNVERIFIED");
   assert.deepEqual(writes,[["POST",fixture.path]]);
   console.log("REAL_WEB_PACKAGE_OWNER_OFFPAGE_EXACT_OK",viewport.width,viewport.width===1440?"LOST_ACK":"CONFIRMED");
  }finally{await context.close();}
 }
 }finally{await browser.close();}
}finally{web.kill("SIGTERM");await new Promise(resolve=>proxy.close(resolve));rmSync(temp,{recursive:true,force:true});}
