import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {nativeReadCalendarEntries} from "../../mobile/src/native-specialist-availability-client.ts";
import {calendarLocalISO,calendarLocalDateTime,calendarDateLabel,calendarExactRange,exactCurrentSlot,conditionalSchedulePolicyRequest,conditionalScheduleSlotRequest} from "../../../packages/contracts/src/specialist-calendar.ts";
const api=process.env.APGIC_SPECIALIST_OFFER_ORIGIN,fixture=JSON.parse(process.env.APGIC_SPECIALIST_OFFER_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const zone="Europe/Moscow",identity=fixture.ownerID,session={baseURL:api,sessionCookie:fixture.owner},current=()=>true;
const endOf=from=>new Date(Date.parse(from)+40*60000).toISOString();
const web=await startOwnedNext({api,readyPath:"/",prefix:"apg-specialist-offer-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});

 try{
 for(const [viewport,local] of [[{width:390,height:844},fixture.phoneStart],[{width:1440,height:900},fixture.desktopStart]]){
  const c=await browser.newContext({viewport,timezoneId:"America/Los_Angeles",ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await c.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const p=await c.newPage();await p.goto(tlsBase+"/specialist");
   const nav=p.getByRole("navigation",{name:"Навигация кабинета специалиста"});
   await nav.getByRole("button",{name:"Услуги и цены"}).click();
   await p.getByLabel("Опубликованный продукт").selectOption(fixture.product);
   await p.getByLabel("Направление консультации").selectOption("anxiety");
   await p.getByLabel("Цена консультации, ₽").fill("2500");
   let creates=0,reads=0,offerID="",key="",dropRead=viewport.width===1440;
   await p.route(url=>url.pathname==="/v1/specialist/offers/confirmed-owner",async route=>{
    const req=route.request();assert.equal(req.headers()["x-specialist-schedule-identity"],identity);
    if(req.method()==="POST"){
     creates++;key=req.headers()["idempotency-key"];assert.ok(key);
     const res=await route.fetch();assert.equal(res.status(),201);const data=await res.json();offerID=data.offer.id;await route.abort("failed");
    }else{
     reads++;assert.equal(new URL(req.url()).searchParams.get("request_id"),key);
     if(dropRead){dropRead=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}})}else await route.continue();
    }
   });
   await p.getByRole("button",{name:"Сохранить платное предложение"}).click();
   if(viewport.width===1440)await p.getByRole("button",{name:"Проверить сохранение предложения"}).click();
   await p.getByText("Предложение подтверждено сервером.",{exact:false}).waitFor();
   assert.equal(creates,1);assert.equal(reads,viewport.width===1440?2:1);assert.ok(offerID);
   await p.getByRole("button",{name:"Добавить доступное время в расписании"}).click();
   const panel=p.getByRole("region",{name:"Календарь и записи специалиста"});
   await panel.getByText("Часовой пояс рабочего календаря:",{exact:false}).waitFor();
   assert.match(await panel.getByText("Часовой пояс рабочего календаря:",{exact:false}).innerText(),/Europe\/Moscow/);
   await panel.getByRole("button",{name:"Добавить свободное время"}).click();
   assert.equal(await panel.getByLabel("Услуга").inputValue(),offerID);
   const from=calendarLocalISO(local,zone),until=endOf(from);
   await panel.getByLabel("Начало",{exact:true}).fill(local);
   await panel.getByLabel("Окончание",{exact:true}).fill(calendarLocalDateTime(until,zone).slice(0,16));
   let slotWrites=0,legacyWrites=0;
   await p.route("**/v1/specialist/offers/"+offerID+"/slots",async route=>{legacyWrites++;await route.abort("failed")});
   await p.route("**/v1/specialist/offers/"+offerID+"/slots/confirmed-owner",async route=>{
    const body=route.request().postDataJSON();assert.equal(Date.parse(body.starts_at),Date.parse(from));assert.equal(body.expected_policy.timezone,zone);
    slotWrites++;await route.continue();
   });
   await panel.getByRole("button",{name:"Создать",exact:true}).click();
   await panel.getByText("Точное свободное время сохранено и проверено.",{exact:true}).waitFor();
   assert.equal(slotWrites,1);assert.equal(legacyWrites,0);
   const row=exactCurrentSlot(await nativeReadCalendarEntries(session,identity,current,calendarExactRange(from)),offerID,from,until);assert.ok(row);
   console.log("REAL_SIGNED_NATIVE_SPECIALIST_OFFER_SLOT_READ_OK",viewport.width);
   await nav.getByRole("button",{name:"Услуги и цены"}).click();
   await p.getByLabel("Предложение для свободного времени").selectOption(offerID);
   let pauseWrites=0,pauseReads=0;
   await p.route("**/v1/specialist/offers/"+offerID+"/pause/confirmed-owner",async route=>{pauseWrites++;const res=await route.fetch();assert.equal(res.status(),200);await route.abort("failed")});
   await p.route("**/v1/specialist/offers/"+offerID+"/confirmed-owner",async route=>{pauseReads++;await route.continue()});
   await p.getByRole("button",{name:"Остановить предложение и изменить цену"}).click();
   await p.getByText("Предложение остановлено.",{exact:false}).waitFor();
   assert.equal(pauseWrites,1);assert.equal(pauseReads,1);
   const result=await fetch(api+"/v1/specialist/offers/"+offerID+"/confirmed-owner",{headers:{Cookie:fixture.owner,"X-Specialist-Schedule-Identity":identity}});assert.equal(result.status,200);assert.equal((await result.json()).offer.state,"PAUSED");
   console.log("REAL_WEB_SPECIALIST_OFFER_RECOVERY_OK",viewport.width);
  }finally{await c.close()}
 }
 }finally{await browser.close()}
}finally{await web.close();}
