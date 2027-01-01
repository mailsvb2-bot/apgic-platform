import assert from "node:assert/strict";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {chromium} from "@playwright/test";
const api=process.env.APGIC_ORGANIZER_HISTORY_ORIGIN,fixture=JSON.parse(process.env.APGIC_ORGANIZER_HISTORY_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const web=await startOwnedNext({api,readyPath:"/organization/live-events",prefix:"apg-organizer-history-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try {
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);
   let writes=0;await context.route("**/*",route=>{const req=route.request();const url=new URL(req.url());if(url.origin!==tlsBase)return route.abort();if(url.pathname.startsWith("/v1/")&&req.method()!=="GET")writes++;return route.continue();});
   const page=await context.newPage();await page.goto(tlsBase+"/organization/live-events");
   const cards=page.locator("li.live-event-card"),card=id=>cards.filter({has:page.locator('a[href="/live-events/'+id+'"]')});
   await cards.first().waitFor();assert.equal(await cards.count(),50);
   const draft=`Unsaved history draft ${width}`;
   await page.getByLabel("Название",{exact:true}).fill(draft);
   const description=page.locator("form.live-form textarea");assert.equal(await description.count(),1);await description.fill("Unfinished description");
   let nextReads=0;let exactCursor="",failSwitch=false;
   await page.route(url=>url.pathname===`/v1/organizations/${fixture.org}/live-events/owner-v1`&&url.searchParams.has("after"),async route=>{
    const cursor=new URL(route.request().url()).searchParams.get("after");
    if(nextReads<2){
     nextReads++;
     if(nextReads===1){exactCursor=cursor;const real=await route.fetch();assert.equal(real.status(),200);const payload=await real.json();assert.equal(payload.identity_id,fixture.ownerID);assert.equal(payload.organization_id,fixture.org);assert.equal(payload.events.length,50);return route.fulfill({status:503,body:"{}"});}
     assert.equal(cursor,exactCursor);
    }
    if(failSwitch){
      failSwitch=false;const real=await route.fetch();assert.equal(real.status(),200);const payload=await real.json();assert.equal(payload.identity_id,fixture.ownerID);assert.equal(payload.organization_id,fixture.org);return route.fulfill({status:503,body:"{}"});
    }
    return route.continue();
   });
   const seen=new Set();let pageNo=1;
   while(true){
    const links=await cards.locator("h3 a").evaluateAll(els=>els.map(e=>e.getAttribute("href")));
    for(const item of links){assert.ok(!seen.has(item));seen.add(item)}
    const next=page.getByRole("button",{name:"Следующие мероприятия"});
    if(!await next.count())break;
    await next.click();
    if(pageNo===1){
      const retry=page.getByRole("button",{name:"Повторить загрузку страницы мероприятий",exact:true});
      await retry.waitFor({timeout:5000});assert.equal(await cards.count(),0);
      assert.equal(await page.getByLabel("Название",{exact:true}).inputValue(),draft);
      assert.equal(await page.getByRole("button",{name:"Создать черновик",exact:true}).isEnabled(),false);
      await retry.click();await page.getByText("Страница 2",{exact:true}).waitFor();await cards.first().waitFor();
      assert.equal(await page.getByLabel("Название",{exact:true}).inputValue(),draft);assert.equal(await description.inputValue(),"Unfinished description");assert.equal(nextReads,2);assert.equal(writes,0);assert.equal(await retry.count(),0);
      console.log("REAL_WEB_ORGANIZER_TRANSIENT_PAGE_RECOVERY_OK",width);
    }
    pageNo++;await page.getByText("Страница "+pageNo,{exact:true}).waitFor();await cards.first().waitFor();
   }
   assert.equal(seen.size,253);assert.equal(pageNo,6);assert.equal(await cards.count(),3);
   await card(fixture.tail).getByText("CANCELLED",{exact:true}).waitFor();
   const cancel=card(width===390?fixture.cancelPhone:fixture.cancelDesktop);
   await cancel.getByRole("button",{name:"Посещаемость",exact:true}).click();
   await cancel.getByText("Подтверждённых данных об участии пока нет.",{exact:true}).waitFor();
   await cancel.getByText("Текущих не отменённых регистраций: 0.",{exact:true}).waitFor();
   await cancel.getByText("Всего зарегистрировавшихся (сохранённые записи): 0.",{exact:true}).waitFor();
   await cancel.getByRole("button",{name:"Отменить мероприятие",exact:true}).click();
   await cancel.getByText("CANCELLED",{exact:true}).waitFor();
   assert.equal(await cancel.getByRole("button",{name:"Отменить мероприятие",exact:true}).count(),0);
   await page.getByRole("button",{name:"Предыдущие мероприятия"}).click();
   await page.getByText("Страница 5",{exact:true}).waitFor();await cards.first().waitFor();assert.equal(await cards.count(),50);
   failSwitch=true;await page.getByRole("button",{name:"Следующие мероприятия"}).click();
   const privateRetry=page.getByRole("button",{name:"Повторить загрузку страницы мероприятий",exact:true});
   await privateRetry.waitFor();await page.getByRole("alert").filter({hasText:"Страница мероприятий пока не подтверждена"}).waitFor();
   assert.equal(await page.getByLabel("Название",{exact:true}).inputValue(),draft);
   await setCookie(fixture.other);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await card(fixture.foreignEvent).waitFor();assert.equal(await privateRetry.count(),0);assert.equal(await page.getByLabel("Название",{exact:true}).inputValue(),"");assert.equal(await cards.count(),width===390?1:2);assert.equal(await card(fixture.tail).count(),0);
   await page.getByLabel("Название",{exact:true}).fill("Synthetic newly created organizer event "+width);
   await page.getByLabel("Начало",{exact:true}).fill(new Date(Date.now()+24*60*60*1000).toISOString().slice(0,16));
   await page.getByRole("button",{name:"Создать черновик"}).click();
   await page.getByRole("heading",{name:"Synthetic newly created organizer event "+width,exact:true}).waitFor();
   await page.getByRole("button",{name:"Вернуться к списку мероприятий"}).click();await card(fixture.foreignEvent).waitFor();
   assert.equal(await cards.count(),width===390?2:3);
   console.log("REAL_WEB_ORGANIZER_ALL_253_AND_EXACT_TAIL_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{await web.close();}
