import {createRequire} from "node:module";
import {mkdtemp,rm} from "node:fs/promises";
import {tmpdir} from "node:os";
import {dirname,join} from "node:path";
import {fileURLToPath} from "node:url";
import assert from "node:assert/strict";
const require=createRequire(import.meta.url),here=dirname(fileURLToPath(import.meta.url));
const {webpack}=require("next/dist/compiled/webpack/webpack");
const webModules=dirname(dirname(require.resolve("react/package.json")));
// This is an explicit host emulation, not an Android/iOS device acceptance.
// Real signed purchase and authorization transport are verified separately.
async function runNativeComponentEmulation(browser,entry,scenario){
 const output=await mkdtemp(join(tmpdir(),"apgic-native-purchase-foreground-"));
 try{
  await new Promise((resolve,reject)=>webpack({mode:"development",devtool:false,
   entry:join(here,entry),output:{path:output,filename:"bundle.js"},
   resolve:{extensions:[".tsx",".ts",".jsx",".js"],alias:{"react-native":join(here,"rn-adapter.jsx"),react:dirname(require.resolve("react/package.json")),"react-dom":dirname(require.resolve("react-dom/package.json"))},modules:[webModules,"node_modules"]},
   module:{rules:[{test:/\.[jt]sx?$/,exclude:/node_modules/,use:join(here,"ts-loader.cjs")}]},optimization:{minimize:false}},(error,stats)=>error||stats.hasErrors()?reject(error||Error(stats.toString({errors:true,warnings:true}))):resolve()));
  for(const width of [390,1440]){
   const context=await browser.newContext({viewport:{width,height:900}});
   try{
    const page=await context.newPage();await page.route("**/*",route=>route.abort());
    await page.setContent('<div id="root"></div>');await page.addScriptTag({path:join(output,"bundle.js")});
    await scenario(page,width);
   }finally{await context.close();}
  }
 }finally{await rm(output,{recursive:true,force:true});}
}

export async function runNativePurchaseForegroundEmulation(browser){
 return runNativeComponentEmulation(browser,"entry.jsx",async(page,width)=>{
    await page.getByRole("button",{name:"Проверить заказы консультаций"}).click();
    await page.getByRole("button",{name:"Открыть отклик о завершённой консультации"}).click();
    const report=page.getByRole("button",{name:"Сохранить мой отклик"});await report.waitFor();
    await page.getByRole("radio",{name:"Лучше",exact:true}).click();await page.getByRole("radio",{name:"5 из 5"}).click();assert.equal(await report.isEnabled(),true);
    await page.evaluate(()=>{window.originalNode=document.querySelector('[aria-label="native-consultation-journey"]');window.moved=true;window.hold=true;window.setAppState("background");});
    await page.waitForFunction(()=>window.originalNode.isConnected&&window.originalNode.parentElement.style.display==="none");
    await page.evaluate(()=>window.setAppState("active"));await page.waitForFunction(()=>typeof window.release==="function");assert.equal(await report.isVisible(),false);
    await page.evaluate(()=>window.release());await report.waitFor();
    assert.equal(await page.evaluate(()=>document.querySelector('[aria-label="native-consultation-journey"]')===window.originalNode),true);
    assert.equal(await page.getByRole("radio",{name:"Лучше",exact:true}).getAttribute("aria-checked"),"true");assert.equal(await page.getByRole("radio",{name:"5 из 5"}).getAttribute("aria-checked"),"true");
    await report.click();const retry=page.getByRole("button",{name:"Повторить отправку отклика"});await retry.waitFor();await page.getByText("Сохранение не подтверждено. Повторите отправку той же оценки.").waitFor();
    await page.evaluate(()=>{window.hold=true;window.release=null;window.setAppState("background");});await page.waitForFunction(()=>window.originalNode.parentElement.style.display==="none");
    await page.evaluate(()=>window.setAppState("active"));await page.waitForFunction(()=>typeof window.release==="function");await page.evaluate(()=>window.release());await retry.waitFor();
    await retry.click();await page.getByText("Ваш отклик сохранён.").waitFor();
    const posts=await page.evaluate(()=>window.posts);assert.equal(posts.length,2);assert.equal(posts[0].idempotency_key,posts[1].idempotency_key);
    await page.evaluate(()=>{window.revoked=true;window.setAppState("background");});await page.evaluate(()=>window.setAppState("active"));await page.getByText("Доступ по выбранному заказу больше не подтверждён.").waitFor();assert.equal(await page.locator('[aria-label="native-consultation-journey"]').count(),0);
    console.log("ACTUAL_NATIVE_COMPONENT_FOREGROUND_EMULATION_OK",width);
 });
}
export async function runNativeAcademyPurchaseEmulation(browser){
 return runNativeComponentEmulation(browser,"entry-academy.jsx",async(page,width)=>{
  const panel=page.getByLabel("Мои покупки курсов");
  await panel.getByRole("button",{name:"Проверить покупки курсов"}).click();
  await panel.getByRole("button",{name:"Детали исходной покупки"}).click();
  const detail=panel.getByLabel("Детали покупки курса");
  await detail.getByText("Fixture Course",{exact:true}).waitFor();
  await page.evaluate(()=>{window.historyDown=true;window.setAppState("background")});
  await detail.waitFor({state:"detached"});
  await page.evaluate(()=>window.setAppState("active"));
  await panel.getByText("Не удалось загрузить список покупок.").waitFor();
  await detail.getByText("Fixture Course",{exact:true}).waitFor();
  const open=detail.getByRole("link",{name:/Открыть покупку в APGIC/});
  await open.click();
  await page.waitForFunction(()=>window.openedURLs.length===1);
  const proof=await page.evaluate(()=>({urls:window.openedURLs,reads:window.reads}));
  assert.match(proof.urls[0],/^https:\/\/apgic\.ru\/personal\?course-order=00000000-0000-4000-8000-000000000002#course-purchase-detail$/);
  assert.equal(proof.reads.at(-1),"/v1/academy/bank/orders/00000000-0000-4000-8000-000000000002");
  await page.evaluate(()=>{window.historyDenied=true;window.holdExact=true;window.setAppState("background")});
  await page.evaluate(()=>window.setAppState("active"));
  await page.waitForFunction(()=>window.lost===1&&typeof window.releaseExact==="function");
  await page.evaluate(()=>window.releaseExact());
  await detail.waitFor({state:"detached"});
  assert.equal(await page.evaluate(()=>window.openedURLs.length),1);
  console.log("ACTUAL_NATIVE_ACADEMY_INDEPENDENT_ORDER_EMULATION_OK",width);
 });
}
export async function runNativeLiveEventPurchaseEmulation(browser){
 return runNativeComponentEmulation(browser,"entry-live-event.jsx",async(page,width)=>{
  page.setDefaultTimeout(5000);
  const panel=page.getByLabel("Мои платные мероприятия"),detail=panel.getByLabel("Исходный резерв мероприятия");
  await panel.getByRole("button",{name:"Проверить мероприятия"}).click();
  const selection=panel.getByRole("button",{name:"Открыть исходный резерв"});await selection.waitFor();
  await page.evaluate(()=>window.listDown=true);await selection.click();
  await detail.getByText("Fixture Paid Event",{exact:true}).waitFor();
  assert.equal(await page.evaluate(()=>window.listReads),1);
  await page.evaluate(()=>{window.refunded=true;window.setAppState("background");});
  await detail.waitFor({state:"detached"});await page.evaluate(()=>window.setAppState("active"));
  await detail.getByText(/Подтверждённый возврат:/).waitFor();
  assert.equal(await page.evaluate(()=>window.listReads),1);
  await page.evaluate(()=>{window.exactDown=true;window.setAppState("background");});
  await detail.waitFor({state:"detached"});await page.evaluate(()=>window.setAppState("active"));
  const retry=panel.getByRole("button",{name:"Повторить проверку исходного резерва"});await retry.waitFor();
  await page.evaluate(()=>window.exactDown=false);await retry.click();await detail.getByText(/Подтверждённый возврат:/).waitFor();
  assert.equal(await page.evaluate(()=>window.listReads),1);
  await page.evaluate(()=>{window.holdOnce=true;window.setAppState("background");});
  await detail.waitFor({state:"detached"});await page.evaluate(()=>window.setAppState("active"));
  await page.waitForFunction(()=>typeof window.releaseExact==="function");
  await page.evaluate(()=>{window.setAppState("background");window.denied=true;window.setAppState("active");});
  await page.waitForFunction(()=>window.lost===1);await page.evaluate(()=>window.releaseExact());
  await detail.waitFor({state:"detached"});assert.equal(await page.evaluate(()=>window.listReads),1);
  console.log("ACTUAL_NATIVE_LIVE_PURCHASE_EXACT_EMULATION_OK",width);
 });
}

export async function runNativeBookingCalendarEmulation(browser){
 return runNativeComponentEmulation(browser,"entry-booking-calendar.jsx",async(page,width)=>{
  const button=page.getByRole("button",{name:"Экспорт .ics в браузере (может потребоваться вход)"});
  await button.waitFor();await button.click();
  await page.waitForFunction(()=>window.opened.length===1);
  assert.deepEqual(await page.evaluate(()=>window.opened),["https://apgic.ru/bookings/00000000-0000-4000-8000-000000000010/calendar"]);
  await page.evaluate(()=>window.mode="invalid");await button.click();
  await page.getByText("Не удалось подтвердить актуальный файл календаря. Проверьте запись и повторите.").waitFor();
  assert.equal(await page.evaluate(()=>window.opened.length),1);
  await page.evaluate(()=>window.mode="foreign");await button.click();
  await page.waitForFunction(()=>window.lost===1);
  assert.equal(await page.evaluate(()=>window.opened.length),1);
  console.log("ACTUAL_NATIVE_BOOKING_CALENDAR_OWNER_OK",width);
 });
}
