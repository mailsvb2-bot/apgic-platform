import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
const api=process.env.APGIC_ORGANIZER_ATTENDANCE_ORIGIN,fixture=JSON.parse(process.env.APGIC_ORGANIZER_ATTENDANCE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const web=await startOwnedNext({api,readyPath:"/organization/live-events",prefix:"apg-organizer-attendance-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try {
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);
   let writes=0;await context.route("**/*",route=>{const req=route.request();if(new URL(req.url()).origin!==tlsBase)return route.abort();if(req.url().includes("/v1/")&&req.method()!=="GET")writes++;return route.continue()});
   const page=await context.newPage();await page.goto(tlsBase+"/organization/live-events");
   const cards=page.locator("li.live-event-card"),card=id=>cards.filter({has:page.locator('a[href="/live-events/'+id+'"]')});
   const expectText=async(locator,text)=>locator.getByText(text,{exact:true}).waitFor();
   const confirmed=card(fixture.verified),transport=card(fixture.transport),unknown=card(fixture.unknown);
   await confirmed.getByRole("button",{name:"Посещаемость",exact:true}).click();
   await expectText(confirmed,"Участие подтверждено медиасервисом: 1.");
   await expectText(confirmed,"Текущих не отменённых регистраций: 0.");
   await expectText(confirmed,"Всего зарегистрировавшихся (сохранённые записи): 1.");
   await transport.getByRole("button",{name:"Посещаемость",exact:true}).click();
   await expectText(transport,"Есть только подтверждённые события подключения: 1. Участие медиасервисом не подтверждено.");
   await expectText(transport,"Текущих не отменённых регистраций: 1.");
   await expectText(transport,"Всего зарегистрировавшихся (сохранённые записи): 1.");
   await unknown.getByRole("button",{name:"Посещаемость",exact:true}).click();
   await expectText(unknown,"Подтверждённых данных об участии пока нет.");
   await expectText(unknown,"Текущих не отменённых регистраций: 0.");
   await expectText(unknown,"Всего зарегистрировавшихся (сохранённые записи): 0.");
   assert.equal(writes,0);
   await setCookie(fixture.other);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await page.getByText("Пока нет сохранённых мероприятий.",{exact:true}).waitFor();assert.equal(await confirmed.count(),0);assert.equal(await transport.count(),0);assert.equal(await unknown.count(),0);
   console.log("REAL_WEB_ORGANIZER_ATTENDANCE_THREE_EVIDENCE_STATES_READ_ONLY_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{await web.close();}
