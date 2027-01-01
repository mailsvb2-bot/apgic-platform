// Real signed isolated Academy owner and PostgreSQL. No external notification
// provider or personal records; native transport exercises actual API reads.
import assert from "node:assert/strict";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {chromium} from "@playwright/test";
import {nativeAcademyNoticeRequest} from "../../mobile/src/native-academy-notices.ts";
import {academyLearningNoticeLabels,readAcademyLearningNoticePage,readAcademyNoticePreferences,saveAcademyNoticePreferences} from "../../../packages/contracts/src/academy-learning-notices.ts";
const api=process.env.APGIC_ACADEMY_LEARNING_NOTICE_ORIGIN,fixture=JSON.parse(process.env.APGIC_ACADEMY_LEARNING_NOTICE_FIXTURE||"{}");assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=cookie=>nativeAcademyNoticeRequest({baseURL:api,sessionCookie:cookie},()=>true);
const owned=await readAcademyLearningNoticePage(native(fixture.owner),"",fixture.ownerID);assert.equal(owned.items.length,7);assert.ok(owned.items.every(n=>n.state==="TRANSPORT_NOT_CONFIGURED"));assert.equal(owned.items.filter(n=>n.purpose==="ACADEMY_LESSON_COMPLETED").length,2);
const partial=await readAcademyLearningNoticePage(native(fixture.partial),"",fixture.partialID);assert.deepEqual(new Set(partial.items.map(n=>n.purpose)),new Set(["ACADEMY_ASSESSMENT_REVIEWED","ACADEMY_CERTIFICATE_REVOKED"]));
await assert.rejects(readAcademyLearningNoticePage(native(fixture.partial),"",fixture.ownerID));
const off=native(fixture.off),prefs=await readAcademyNoticePreferences(off,fixture.offID);
const disabled=await saveAcademyNoticePreferences(off,fixture.offID,{...prefs.preferences,enabled:false});assert.equal(disabled.preferences.enabled,false);assert.equal((await readAcademyLearningNoticePage(off,"",fixture.offID)).items.length,0);
await saveAcademyNoticePreferences(off,fixture.offID,prefs.preferences);assert.equal((await readAcademyLearningNoticePage(off,"",fixture.offID)).items.length,0);
console.log("REAL_NATIVE_SIGNED_ACADEMY_LEARNING_NOTICES_OK");
const web=await startOwnedNext({api,readyPath:"/academy",prefix:"apg-academy-learning-notice-"}),{tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);const page=await context.newPage();let reads=0;
   await page.route("**/v1/academy/me/learning-notices**",route=>{reads++;return route.continue()});
   await page.goto(tlsBase+"/academy");await page.getByRole("button",{name:"Моё обучение",exact:true}).click();
   const panel=page.getByRole("region",{name:"Уведомления об обучении"}),check=panel.getByRole("button",{name:"Проверить уведомления об обучении"});await panel.waitFor();assert.equal(reads,0);
   await check.click();await panel.getByText(academyLearningNoticeLabels.ACADEMY_CERTIFICATE_REVOKED,{exact:true}).waitFor();
   assert.equal(await panel.getByText("Уведомление создано. Внешняя доставка не настроена.",{exact:true}).count(),7);
   assert.equal(await panel.getByText("SYNTHETIC_ANSWER_NEVER_NOTICE",{exact:false}).count(),0);
   await panel.getByRole("button",{name:"Настроить уведомления"}).click();await panel.getByRole("checkbox",{name:"Разрешить уведомления"}).waitFor();
   // Keep the history visible while saving; only the auxiliary GET fails.
   // The POST and its signed canonical preference readback are never intercepted.
   await check.click();await panel.getByText(academyLearningNoticeLabels.ACADEMY_CERTIFICATE_REVOKED,{exact:true}).waitFor();
   let posts=0,history503=0;
   await page.route("**/v1/academy/me/notifications",route=>{if(route.request().method()==="POST")posts++;return route.continue()});
   await page.unroute("**/v1/academy/me/learning-notices**");
   await page.route("**/v1/academy/me/learning-notices**",route=>{history503++;assert.equal(route.request().headers()["x-academy-notification-identity"],fixture.ownerID);return route.fulfill({status:503,body:"Synthetic history projection temporarily unavailable"});});
   await panel.getByRole("checkbox",{name:"Разрешить уведомления"}).uncheck();await panel.getByRole("button",{name:"Сохранить согласия"}).click();await panel.getByText("Настройки уведомлений сохранены.",{exact:true}).waitFor();
   await panel.getByText("История уведомлений временно недоступна.",{exact:true}).waitFor();
   const confirmed=await readAcademyNoticePreferences(native(fixture.owner),fixture.ownerID);
   assert.equal(confirmed.preferences.enabled,false);assert.equal(posts,1);assert.equal(history503,1);
   assert.equal(await panel.getByRole("checkbox",{name:"Разрешить уведомления"}).isChecked(),false);
   assert.equal(await panel.getByText("Не удалось подтвердить уведомления текущего аккаунта. Повторите проверку.",{exact:true}).count(),0);
   assert.equal(await panel.getByText(academyLearningNoticeLabels.ACADEMY_CERTIFICATE_REVOKED,{exact:true}).count(),0);
   await page.unroute("**/v1/academy/me/learning-notices**");
   await check.click();await panel.getByText("Уведомления об обучении отключены.",{exact:true}).waitFor();assert.equal(posts,1);assert.equal(await panel.getByText(academyLearningNoticeLabels.ACADEMY_CERTIFICATE_REVOKED,{exact:true}).count(),0);
   await page.unroute("**/v1/academy/me/notifications");
   console.log("REAL_WEB_ACADEMY_PREFERENCE_HISTORY_503_OK",viewport.width);
   await panel.getByRole("checkbox",{name:"Разрешить уведомления"}).check();for(const name of ["События обучения","Результаты проверки","Сертификаты"])await panel.getByRole("checkbox",{name}).check();await panel.getByRole("button",{name:"Сохранить согласия"}).click();await panel.getByText("Настройки уведомлений сохранены.",{exact:true}).waitFor();
   await check.click();await panel.getByText(academyLearningNoticeLabels.ACADEMY_CERTIFICATE_REVOKED,{exact:true}).waitFor();assert.equal(await panel.getByText("Уведомление создано. Внешняя доставка не настроена.",{exact:true}).count(),7);
   // Actual signed owner changes while a GET is in flight. No old receipts
   // remain; subsequent explicit check only shows the new owner's categories.
   await page.unroute("**/v1/academy/me/learning-notices**");let resolveSwitch;const switched=new Promise(resolve=>{resolveSwitch=resolve});
   await page.route("**/v1/academy/me/learning-notices**",async route=>{assert.equal(route.request().headers()["x-academy-notification-identity"],fixture.ownerID);const reply=await route.fetch();assert.equal(reply.status(),200);await context.clearCookies();await setCookie(fixture.partial);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await route.fulfill({response:reply}).catch(()=>{});resolveSwitch();});
   await check.click();await switched;await page.unroute("**/v1/academy/me/learning-notices**");assert.equal(await panel.getByText("Уведомление создано. Внешняя доставка не настроена.",{exact:true}).count(),0);
   await check.click();await panel.getByText(academyLearningNoticeLabels.ACADEMY_CERTIFICATE_REVOKED,{exact:true}).waitFor();assert.equal(await panel.getByText("Уведомление создано. Внешняя доставка не настроена.",{exact:true}).count(),2);assert.equal(await panel.getByText(academyLearningNoticeLabels.ACADEMY_LEARNER_ENROLLED,{exact:true}).count(),0);
   console.log("REAL_SIGNED_WEB_ACADEMY_LEARNING_NOTICES_OK",viewport.width);
   // New read-only admin oversight uses a real signed owner grant and canonical
   // notification receipts, not an intercepted registry response.
   await context.clearCookies();await setCookie(fixture.admin);await page.goto(tlsBase+"/admin");
   await page.getByRole("button",{name:"Уведомления",exact:true}).click();
   const registry=page.getByRole("region",{name:"Реестры платформы"});
   await registry.getByLabel("Контур уведомлений").selectOption("ACADEMY_LEARNING");
   await registry.getByRole("button",{name:"Следующая страница"}).waitFor();
   assert.equal(await registry.getByRole("row").count(),51);
   await registry.getByRole("button",{name:"Следующая страница"}).click();
   await registry.getByRole("button",{name:"Первая страница"}).waitFor();
   assert.equal(await registry.getByRole("row").count(),12);
   await registry.getByLabel("Вид идентификатора").selectOption("resource_id");
   await registry.getByLabel("Найти запись по ID").fill(fixture.enrollment);
   await registry.getByRole("button",{name:"Найти",exact:true}).click();
   await registry.getByText("Уведомление зарегистрировано; доставка не подключена",{exact:true}).first().waitFor();
   assert.equal(await registry.getByText("Уведомление зарегистрировано; доставка не подключена",{exact:true}).count(),7);
   assert.equal(await registry.getByRole("button",{name:"Приоритетный повтор"}).count(),0);
   const person=native(fixture.owner),ownerPrefs=await readAcademyNoticePreferences(person,fixture.ownerID);
   await saveAcademyNoticePreferences(person,fixture.ownerID,{...ownerPrefs.preferences,enabled:false});
   await registry.getByRole("button",{name:"Обновить",exact:true}).click();
   await registry.getByText("Историческая запись; согласие на эту категорию отключено",{exact:true}).first().waitFor();
   assert.equal(await registry.getByText("Историческая запись; согласие на эту категорию отключено",{exact:true}).count(),7);
   await saveAcademyNoticePreferences(person,fixture.ownerID,ownerPrefs.preferences);
   // Late real admin response after session change must not display records.
   let resolveAdminSwitch;const adminSwitched=new Promise(resolve=>{resolveAdminSwitch=resolve});
   await page.route("**/v1/admin/records/notifications**",async route=>{
    assert.equal(route.request().headers()["x-apgic-admin-identity"],fixture.adminID);
    const response=await route.fetch();assert.equal(response.status(),200);
    await context.clearCookies();await setCookie(fixture.partial);
    await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
    await route.fulfill({response}).catch(()=>{});resolveAdminSwitch();
   });
   await registry.getByRole("button",{name:"Обновить",exact:true}).click();await adminSwitched;
   await page.getByText("Нет полномочий администратора платформы или модератора.",{exact:false}).waitFor();
   assert.equal(await registry.count(),0);
   assert.equal(await page.getByText(fixture.intentID,{exact:true}).count(),0);
   console.log("REAL_SIGNED_WEB_ADMIN_NOTIFICATION_OVERSIGHT_OK",viewport.width);
  }finally{await context.close()}
 }
 }finally{await browser.close()}
}finally{await web.close()}
