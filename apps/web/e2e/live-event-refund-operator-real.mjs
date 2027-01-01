// Actual isolated PostgreSQL + signed session and enrolled TOTP browser journey.
import assert from "node:assert/strict";
import {existsSync,chmodSync} from "node:fs";
import {createHmac} from "node:crypto";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
const api=process.env.APGIC_REFUND_OPERATOR_ORIGIN,users=JSON.parse(process.env.APGIC_REFUND_OPERATOR_USERS||"[]"),id=process.env.APGIC_REFUND_OPERATOR_ID,foreign=process.env.APGIC_REFUND_OPERATOR_FOREIGN,foreignIdentity=process.env.APGIC_REFUND_OPERATOR_FOREIGN_ID,phase=process.env.APGIC_REFUND_OPERATOR_PHASE;
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);assert.equal(users.length,1);const statePath=process.env.APGIC_REFUND_OPERATOR_STATE;assert.ok(statePath);assert.ok(foreignIdentity&&foreignIdentity!==users[0].identity);assert.ok(["requested","confirmed"].includes(phase));
const web=await startOwnedNext({api,readyPath:"/personal",prefix:"apg-event-refund-tls-"});
const {tlsBase}=web;
function totp(secret){
 const alphabet="ABCDEFGHIJKLMNOPQRSTUVWXYZ234567",bytes=[];let bits=0,value=0;
 for(const c of secret){const n=alphabet.indexOf(c);assert.ok(n>=0);value=(value<<5)|n;bits+=5;if(bits>=8){bytes.push((value>>(bits-8))&255);bits-=8;}}
 const counter=Buffer.alloc(8);counter.writeBigUInt64BE(BigInt(Math.floor(Date.now()/30000)));
 const hash=createHmac("sha1",Buffer.from(bytes)).update(counter).digest(),offset=hash.at(-1)&15;
 return String((hash.readUInt32BE(offset)&0x7fffffff)%1000000).padStart(6,"0");
}
async function setCookie(context,value){const split=value.indexOf("=");await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);}
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const [index,width] of [390,1440].entries()){
  const user=users[0],hasState=existsSync(statePath),context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true,...(hasState?{storageState:statePath}:{})});
  try{
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   if(!hasState)await setCookie(context,user.cookie);
   const page=await context.newPage();await page.goto(tlsBase+"/admin");
   if(phase==="requested"){
    await page.getByRole("button",{name:"Мониторинг",exact:true}).click();
    await page.locator('a[href="/finance/operations#live-refund='+id+'"]').click();
   }else{
    await page.getByRole("button",{name:"Финансы",exact:true}).click();
    await page.getByRole("region",{name:"Реестры платформы"}).getByLabel("Раздел").selectOption("refunds");
    await page.locator('a[href="/finance/operations#live-refund='+id+'"]').click();
   }
   const panel=page.getByRole("region",{name:"Доказательства возврата мероприятия"}),check=panel.getByRole("button",{name:"Проверить доказательства возврата"});
   await check.waitFor();await page.waitForFunction(value=>document.getElementById("finance-live-refund")?.value===value,id);assert.equal(await panel.getByLabel("ID возврата мероприятия").inputValue(),id);
   await check.click();
   if(!hasState){
    await panel.getByText("Подтвердите личность в общем блоке MFA и повторите проверку.",{exact:true}).waitFor();
    await page.getByLabel("Одноразовый код").fill(totp(user.secret));
    await page.getByRole("button",{name:"Подтвердить второй фактор"}).click();
    await page.getByText("Код принят.",{exact:false}).waitFor();
    await check.click();
   }
   await panel.getByText(phase==="requested"?"Подписанное доказательство возврата отсутствует":"Подписанный возврат и точная обратная проводка подтверждены",{exact:true}).waitFor();
   assert.equal(await panel.getByText(id,{exact:true}).count(),1);
   assert.equal(await panel.getByText("Подтверждённый возврат",{exact:true}).count(),phase==="confirmed"?1:0);
   if(phase==="confirmed")await panel.getByText("Банк сообщил REFUNDED при предыдущем опросе; это не подтверждает проводку",{exact:true}).waitFor();
   assert.equal(await panel.getByRole("button",{name:/Отправить|Повторить Cancel|Выплатить/}).count(),0);
   if(!hasState){await context.storageState({path:statePath});chmodSync(statePath,0o600);}
   await setCookie(context,foreign);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   // The canonical financial shell revokes its entire private region on
   // account change; a foreign user must not be offered a readback button.
   await page.getByRole("alert").filter({hasText:"Доступ запрещён. Нужна действующая сессия финансового оператора с выданным полномочием."}).waitFor();
   await panel.waitFor({state:"detached"});
   assert.equal(await panel.count(),0);assert.equal(await check.count(),0);
   assert.equal(await page.getByText(id,{exact:true}).count(),0);
   // Direct readback remains forbidden for the exact replacement identity,
   // even with the prior session's refund ID and retained browser state.
   const denied=await page.evaluate(async({refund,identity})=>{
    const personal=await fetch("/v1/client/personal",{credentials:"include",cache:"no-store"});
    const signed=await personal.json();
    const response=await fetch("/v1/finance/operations/live-event-refunds/"+refund,{credentials:"include",cache:"no-store",headers:{"X-Finance-Identity":identity}});
    const body=await response.text();
    return {personalStatus:personal.status,exactIdentity:signed.identity_id===identity,status:response.status,leaked:body.includes(refund)};
   },{refund:id,identity:foreignIdentity});
   assert.deepEqual(denied,{personalStatus:200,exactIdentity:true,status:403,leaked:false});
   console.log("REAL_WEB_EVENT_REFUND_OPERATOR_OK",phase,width);
  }finally{await context.close()}
 }
 }finally{await browser.close()}
}finally{await web.close();}
