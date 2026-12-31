import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
const api=process.env.APGIC_ONBOARDING_TEST_ORIGIN,fixture=JSON.parse(process.env.APGIC_ONBOARDING_TEST_FIXTURE||"null");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);assert.ok(fixture);
const port=43640,tlsPort=43641,base=`http://127.0.0.1:${port}`,tlsBase=`https://127.0.0.1:${tlsPort}`;
const dir=mkdtempSync(join(tmpdir(),"apg-onboarding-tls-")),cert=join(dir,"cert.pem"),key=join(dir,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(tlsPort,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/specialist")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [1440,390]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(fixture.cookie);
   const page=await context.newPage();await page.goto(tlsBase+"/specialist");
   const name=page.getByLabel("Имя для публичного профиля"),save=page.getByRole("button",{name:"Сохранить профиль"});await save.waitFor();await page.getByRole("region",{name:"Кабинет специалиста"}).waitFor();
   const profilePath="/v1/specialist/profile/confirmed-owner",evidencePath="/v1/specialist/evidence/confirmed-owner",reads=[],writes=[];
   await page.route("**"+profilePath,async r=>{if(r.request().method()==="GET"){reads.push(r.request().headers()["x-specialist-onboarding-identity"]);return r.continue();}writes.push("profile");assert.equal(r.request().headers()["x-specialist-onboarding-identity"],fixture.owner);const result=await r.fetch();assert.equal(result.status(),200);return r.abort("connectionreset");});
   await name.fill("Synthetic browser owner "+width);await save.click();await page.getByText("Точное текущее состояние подтверждено сервером; исходный ответ не подтверждён.",{exact:true}).waitFor();assert.deepEqual(writes,["profile"]);assert.ok(reads.includes(fixture.owner));
   const nav=page.getByRole("navigation",{name:"Навигация кабинета специалиста"});await nav.getByRole("button",{name:"Документы"}).click();
   await page.getByLabel("Ссылка или номер подтверждения").fill("synthetic/browser/"+width);
   await page.route("**"+evidencePath,async r=>{writes.push("evidence");assert.equal(r.request().headers()["x-specialist-onboarding-identity"],fixture.owner);const res=await r.fetch();assert.equal(res.status(),201);return r.abort("connectionreset");});
   await page.getByRole("button",{name:"Передать на проверку"}).click();await page.getByText("Точное текущее состояние подтверждено сервером; исходный ответ не подтверждён.",{exact:true}).waitFor();assert.deepEqual(writes,["profile","evidence"]);assert.equal(await page.getByLabel("Ссылка или номер подтверждения").inputValue(),"");
   await nav.getByRole("button",{name:"Профиль"}).click();await name.fill("Synthetic stale edit "+width);
   await page.unroute("**"+profilePath);await setCookie(fixture.foreignCookie);
   let refused=0;await page.route("**"+profilePath,async r=>{if(r.request().method()==="PUT"){assert.equal(r.request().headers()["x-specialist-onboarding-identity"],fixture.owner);const response=await r.fetch();assert.equal(response.status(),403);refused++;return r.fulfill({response});}return r.continue();});
   await save.click();await page.getByText("Сессия специалиста изменилась.",{exact:true}).waitFor();assert.equal(refused,1);assert.equal(await name.inputValue(),"");assert.equal(await page.getByRole("region",{name:"Кабинет специалиста"}).count(),0);
   console.log("REAL_SIGNED_SPECIALIST_ONBOARDING_LOST_ACK_OWNER_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(dir,{recursive:true,force:true})}
