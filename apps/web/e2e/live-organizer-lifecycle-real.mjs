import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
const api=process.env.APGIC_ORGANIZER_LIFECYCLE_ORIGIN,fixture=JSON.parse(process.env.APGIC_ORGANIZER_LIFECYCLE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const web=await startOwnedNext({api,readyPath:"/organization/live-events",prefix:"apg-organizer-lifecycle-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try {

   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();await page.goto(tlsBase+"/organization/live-events");
   const card=id=>page.locator("li.live-event-card").filter({has:page.locator('a[href="/live-events/'+id+'"]')});
   async function lost(id,action,button,target,firstReadFails=false){
    let writes=0,reads=0,committed=false;
    const mutate="**/v1/live-events/"+id+"/"+action+"/owner-v1",read="**/v1/organizations/"+fixture.org+"/live-events/owner-v1?*selected="+id;
    await page.route(mutate,async route=>{writes++;const response=await route.fetch();assert.equal(response.status(),200);assert.equal((await response.json()).state,target);committed=true;await route.abort("failed")});
    await page.route(read,async route=>{if(committed){reads++;if(firstReadFails&&reads===1)return route.fulfill({status:503,body:"{}"})}return route.continue()});
    const item=card(id);await item.getByRole("button",{name:button,exact:true}).click();
    if(firstReadFails){const verify=item.getByRole("button",{name:"Проверить состояние мероприятия",exact:true});await verify.waitFor({timeout:5000});assert.equal(await item.getByRole("button",{name:button,exact:true}).isEnabled().catch(()=>false),false);await verify.click()}
    await item.getByText(target,{exact:true}).waitFor({timeout:5000});
    assert.equal(writes,1);assert.equal(reads,firstReadFails?2:1);
    await page.unroute(mutate);await page.unroute(read)
   }
   const published=fixture["publish"+width];
   await card(published).waitFor();
   await lost(published,"publish","Опубликовать","PUBLISHED",width===1440);
   // Independent attendee's actual signed Web registration, no media entry.
   const client=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
   try{
    const cookie=fixture.attendee,split=cookie.indexOf("=");await client.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
    await client.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
    const learner=await client.newPage();await learner.goto(tlsBase+"/live-events");
    await learner.getByRole("link",{name:"Synthetic publish "+width,exact:true}).click();
    await learner.getByRole("button",{name:"Зарегистрироваться бесплатно",exact:true}).click();
    await learner.getByText("Вы зарегистрированы.",{exact:true}).waitFor();
    await lost(published,"cancel","Отменить мероприятие","CANCELLED");
    await learner.reload();
    await learner.getByText("Мероприятие отменено. Доступ к эфиру закрыт.",{exact:true}).waitFor();
    assert.equal(await learner.getByRole("button",{name:"Получить защищённый вход в эфир"}).count(),0);
    assert.equal(await learner.getByRole("button",{name:"Отменить регистрацию"}).count(),0);
    await learner.goto(tlsBase+"/live-events");
    await learner.getByRole("link",{name:"Synthetic start "+width,exact:true}).waitFor();
    assert.equal(await learner.getByRole("link",{name:"Synthetic publish "+width,exact:true}).count(),0);
   }finally{await client.close()}
   await lost(fixture["start"+width],"start","Начать эфир","LIVE");
   await lost(fixture["complete"+width],"complete","Завершить","COMPLETED");
   console.log("REAL_WEB_FREE_ORGANIZER_LIFECYCLE_LOST_ACK_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{await web.close();}
