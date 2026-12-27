// Local signed PostgreSQL subscription pagination and operator support proof.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {createHmac} from "node:crypto";
import {mkdtempSync,readFileSync,rmSync,existsSync,chmodSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readNativeSubscriptionObservationPage} from "../../mobile/src/native-subscription-observation-page.ts";
const api=process.env.APGIC_STORE_SUPPORT_TEST_ORIGIN,data=JSON.parse(process.env.APGIC_STORE_SUPPORT_TEST_DATA||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const port=43378,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43379";
const temp=mkdtempSync(join(tmpdir(),"apg-store-support-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem"),state=join(temp,"operator-state.json");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const upstream=request(base+req.url,{method:req.method,headers:req.headers},result=>{res.writeHead(result.statusCode??502,result.headers);result.pipe(res)});upstream.on("error",()=>{res.writeHead(502);res.end()});req.pipe(upstream);});
await new Promise(resolve=>proxy.listen(43379,"127.0.0.1",resolve));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
function totp(secret){const alphabet="ABCDEFGHIJKLMNOPQRSTUVWXYZ234567",bytes=[];let bits=0,value=0;for(const c of secret){const n=alphabet.indexOf(c);assert.ok(n>=0);value=(value<<5)|n;bits+=5;if(bits>=8){bytes.push((value>>(bits-8))&255);bits-=8;}}const counter=Buffer.alloc(8);counter.writeBigUInt64BE(BigInt(Math.floor(Date.now()/30000)));const hash=createHmac("sha1",Buffer.from(bytes)).update(counter).digest(),offset=hash.at(-1)&15;return String((hash.readUInt32BE(offset)&0x7fffffff)%1000000).padStart(6,"0");}
async function setCookie(context,value){const split=value.indexOf("=");await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);}
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const native={baseURL:api,sessionCookie:data.owner_cookie};
 const first=await readNativeSubscriptionObservationPage(native,data.owner,data.entitlement,"",()=>true);
 const second=await readNativeSubscriptionObservationPage(native,data.owner,data.entitlement,first.next_cursor,()=>true);
 assert.equal(first.items.length,10);assert.equal(second.items.length,5);assert.equal(first.items[0].current,true);assert.ok(second.items.every(r=>!r.current));assert.equal(new Set([...first.items,...second.items].map(r=>r.event_id)).size,15);
 await assert.rejects(readNativeSubscriptionObservationPage({baseURL:api,sessionCookie:data.foreign_cookie},data.foreign,data.entitlement,"",()=>true));
 await assert.rejects(readNativeSubscriptionObservationPage(native,data.owner,data.entitlement,"00000000-0000-4000-8000-000000000001",()=>true));
 console.log("REAL_NATIVE_SUBSCRIPTION_PAGES_OK");
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   await setCookie(context,data.owner_cookie);
   const page=await context.newPage();await page.goto(tlsBase+"/personal");
   const list=page.getByRole("region",{name:"Подписки в магазинах приложений"});
   await list.getByRole("button",{name:"Проверить подписки"}).click();
   await list.getByRole("link",{name:"Открыть полную историю подписки"}).click();
   const panel=page.getByRole("region",{name:"Полная история подписки"});
   await panel.getByText("Идентификатор подписки для поддержки:",{exact:false}).waitFor();
   assert.equal(await panel.locator("ol > li").count(),10);
   await panel.getByRole("button",{name:"Следующая"}).click();await panel.getByText(/Льготный период.*историческое наблюдение/).waitFor();
   assert.equal(await panel.locator("ol > li").count(),5);assert.equal(await panel.getByText(/текущее подтверждённое наблюдение/).count(),0);
   await panel.getByRole("button",{name:"Предыдущая"}).click();await panel.getByText(/Право отозвано.*текущее подтверждённое наблюдение/).waitFor();
   assert.equal(await panel.locator("ol > li").count(),10);
   await setCookie(context,data.foreign_cookie);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await panel.getByRole("alert").waitFor();assert.equal(await panel.locator("ol > li").count(),0);assert.equal(await panel.getByText(data.entitlement,{exact:true}).count(),0);
   await setCookie(context,data.owner_cookie);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await panel.getByText(data.entitlement,{exact:true}).waitFor();
   await panel.getByRole("link",{name:"Вернуться к подпискам"}).click();
   await list.getByRole("button",{name:"Проверить подписки"}).waitFor();
   console.log("REAL_WEB_SUBSCRIPTION_PAGES_OK",width);
  }finally{await context.close()}
  const hasState=existsSync(state),ops=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true,...(hasState?{storageState:state}:{})});
  try{
   await ops.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   if(!hasState)await setCookie(ops,data.admin_cookie);
   const page=await ops.newPage();await page.goto(tlsBase+"/admin");
   await page.getByRole("button",{name:"Финансы",exact:true}).click();
   const registry=page.getByRole("region",{name:"Реестры платформы"});await registry.getByLabel("Раздел").selectOption("store_subscriptions");
   await page.locator('a[href="/finance/operations#store-subscription='+data.entitlement+'"]').click();
   const panel=page.getByRole("region",{name:"Диагностика подписки магазина"}),check=panel.getByRole("button",{name:"Проверить диагностику подписки"});
   await page.waitForFunction(value=>document.getElementById("finance-store-subscription")?.value===value,data.entitlement);
   await check.click();
   if(!hasState){await panel.getByText("Подтвердите личность в общем блоке MFA и повторите проверку.",{exact:true}).waitFor();await page.getByLabel("Одноразовый код").fill(totp(data.secret));await page.getByRole("button",{name:"Подтвердить второй фактор"}).click();await page.getByText("Код принят.",{exact:false}).waitFor();await check.click();}
   await panel.getByText("Исходное списание подтверждено сохранёнными доказательствами",{exact:true}).waitFor();
   await panel.getByText("Последнее изменение доступа подтверждено подписанным наблюдением",{exact:true}).waitFor();
   await panel.getByText("Подтверждение продления не подключено; срок окончания неизвестен.",{exact:true}).waitFor();
   const fields=await panel.locator("dl > dt, dl > dd").allTextContents();
   for(const [label,value] of [["Подписанные применённые наблюдения","15"],["Подписанные устаревшие наблюдения без изменения доступа","2"],["Последняя принятая последовательность доставки","17"],["Следующая ожидаемая последовательность доставки","18"]])assert.equal(fields[fields.indexOf(label)+1],value);
   if(!hasState){await ops.storageState({path:state});chmodSync(state,0o600);}
   await setCookie(ops,data.foreign_cookie);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await panel.getByText(data.entitlement,{exact:true}).waitFor({state:"detached"});
   await check.click();await panel.getByText("Доступ к диагностике больше не подтверждён.",{exact:true}).waitFor();
   console.log("REAL_WEB_SUBSCRIPTION_OPERATOR_OK",width);
  }finally{await ops.close()}
 }
 }finally{await browser.close()}
}finally{web.kill("SIGTERM");proxy.close();rmSync(temp,{recursive:true,force:true});}
