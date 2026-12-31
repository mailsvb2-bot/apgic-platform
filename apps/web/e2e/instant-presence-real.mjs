// Normal authenticated availability setting and exact readback on isolated PG.
import assert from "node:assert/strict";
import {spawn} from "node:child_process";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
const api=process.env.APGIC_DUTY_PRESENCE_ORIGIN,fixture=JSON.parse(process.env.APGIC_DUTY_PRESENCE_FIXTURE||"null");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);assert.ok(fixture);
const port=43638,base="http://localhost:"+port,path="/v1/instant/presence";
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
async function signedPresence(){
 const response=await fetch(api+path,{headers:{"Cookie":fixture.cookie}});
 assert.equal(response.status,200);return response.json();
}
function browserCookie(cookie){const i=cookie.indexOf("=");return {name:cookie.slice(0,i),value:cookie.slice(i+1),url:"https://localhost:"+port,secure:true,httpOnly:true,sameSite:"Lax"};}
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/specialist/now")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250));}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const width of [1440,390]){
  const context=await browser.newContext({viewport:{width,height:844}});
  try{
   await context.addCookies([browserCookie(fixture.cookie)]);
   await context.route("**/*",route=>new URL(route.request().url()).origin===base?route.continue():route.abort());
   const page=await context.newPage();await page.goto(base+"/specialist/now");
   const status=page.getByText("Текущий статус:");
   const enable=page.getByRole("button",{name:"🟢 Принимать сейчас"}),disable=page.getByRole("button",{name:"Выйти из дежурства"});
   await page.getByLabel("Предложение для дежурства").locator(`option[value="${fixture.offer}"]`).waitFor({state:"attached"});
   await enable.waitFor();assert.equal(await enable.isEnabled(),true);
   assert.match(await status.textContent(),/OFFLINE/);
   const before=await signedPresence(),writes=[],reads=[];
   await page.route("**"+path,async route=>{
    const method=route.request().method();
    if(method==="PUT")writes.push(route.request().postDataJSON());
    if(method==="GET")reads.push(method);
    return route.continue();
   });
   await enable.click();
   await page.getByRole("status").filter({hasText:"Время окончания подтверждено сервером"}).waitFor();
   assert.match(await status.textContent(),/AVAILABLE_NOW/);
   const enabled=await signedPresence();assert.equal(enabled.specialist_identity_id,fixture.owner);assert.equal(enabled.offer_id,fixture.offer);
   assert.equal(enabled.version,before.version+1);assert.ok(Date.parse(enabled.available_until)>Date.now());
   assert.equal(writes.length,1);assert.ok(reads.length>=1);
   await disable.click();
   await page.getByRole("status").filter({hasText:"Дежурство выключено."}).waitFor();
   assert.match(await status.textContent(),/OFFLINE/);
   const disabled=await signedPresence();assert.equal(disabled.specialist_identity_id,fixture.owner);
   assert.equal(disabled.version,enabled.version+1);assert.deepEqual(writes,[{offer_id:fixture.offer,available:true},{offer_id:"",available:false}]);
   assert.ok(reads.length>=2);
   console.log("REAL_WEB_DUTY_PRESENCE_NORMAL_OK",width);
  }finally{await context.close();}
 }
 }finally{await browser.close();}
}finally{web.kill("SIGTERM");}
