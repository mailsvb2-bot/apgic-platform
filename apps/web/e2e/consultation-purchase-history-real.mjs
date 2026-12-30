// Actual isolated signed PostgreSQL + production Next + desktop/mobile browser.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readNativeConsultationPurchases} from "../../mobile/src/native-consultation-purchases.ts";
import {consultationPurchaseMayOpen,parseClientPersonalView,mergeUpcomingPage,mergeHistoryPage} from "../../../packages/contracts/src/client-personal.ts";
import {readPersonalSessionJSON,readPersonalUpcomingPage,resolvePersonalUpcomingFocus,readPersonalHistoryPage} from "../../mobile/src/client-personal-session.ts";
const api=process.env.APGIC_PURCHASE_HISTORY_TEST_ORIGIN, buyers=JSON.parse(process.env.APGIC_PURCHASE_HISTORY_TEST_BUYERS||"[]"),order=process.env.APGIC_PURCHASE_HISTORY_TEST_ORDER,booking=process.env.APGIC_PURCHASE_HISTORY_TEST_BOOKING;
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);assert.equal(buyers.length,2);
const port=Number(process.env.APGIC_PURCHASE_HISTORY_WEB_PORT||43378),tlsPort=Number(process.env.APGIC_PURCHASE_HISTORY_TLS_PORT||43379);
assert.ok(Number.isInteger(port)&&port>1024&&port<65536&&Number.isInteger(tlsPort)&&tlsPort>1024&&tlsPort<65536&&port!==tlsPort);
const base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:"+tlsPort;
const temp=mkdtempSync(join(tmpdir(),"apg-purchase-history-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},result=>{res.writeHead(result.statusCode??502,result.headers);result.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(resolve=>proxy.listen(tlsPort,"127.0.0.1",resolve));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
  for(const [index,buyer] of buyers.entries()){
   const native=await readNativeConsultationPurchases({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,"",()=>true);
   assert.equal(native.identity_id,buyer.identity);
   let historyTail=null;
   if(index===0){
    assert.equal(native.items.length,2);const paid=native.items.find(row=>row.order_id===order);
    assert.ok(paid);assert.equal(paid.booking_id,booking);assert.equal(paid.consultation_purchase.payment_verified,true);assert.equal(consultationPurchaseMayOpen(paid),"ACTIVE");
    assert.equal(consultationPurchaseMayOpen(native.items[0]),null);
    const session={baseURL:api,sessionCookie:buyer.cookie};
    const snapshot=parseClientPersonalView((await readPersonalSessionJSON(session,"/v1/client/personal",{},()=>true)).value);
    assert.equal(snapshot.upcoming.length,30);assert.ok(snapshot.next_upcoming_cursor);
    assert.equal(snapshot.upcoming.some(x=>x.booking_id===booking),false);
    const focused=await resolvePersonalUpcomingFocus(session,snapshot,booking,()=>true);
    assert.equal(focused.item.booking_id,booking);assert.equal(focused.item.consultation_purchase.payment_verified,true);
    const continued=await readPersonalUpcomingPage(session,buyer.identity,snapshot.next_upcoming_cursor,()=>true);
    assert.ok(mergeUpcomingPage(snapshot,continued).upcoming.some(x=>x.booking_id===booking));
    assert.equal(snapshot.history.length,20);assert.ok(snapshot.next_history_cursor);
    const history=await readPersonalHistoryPage(session,buyer.identity,snapshot.next_history_cursor,()=>true);
    const allHistory=mergeHistoryPage(snapshot,history,snapshot.next_history_cursor);
    assert.ok(allHistory.history.length>20);historyTail=history.history[0].booking_id;
   }else assert.equal(native.items.length,0);
   for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
    const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
    const install=async b=>{const split=b.cookie.indexOf("=");await context.addCookies([{name:b.cookie.slice(0,split),value:b.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
    try{
     await install(buyer);const page=await context.newPage();
     await page.route("**/*",route=>new URL(route.request().url()).hostname==="127.0.0.1"?route.continue():route.abort());
     await page.goto(tlsBase+"/personal");
     if(index===0){
      const history=page.locator("section#personal-history");
      assert.equal(await history.locator(`a[href="/bookings/${historyTail}"]`).count(),0);
      await history.getByRole("button",{name:"Показать более ранние записи"}).click();
      await history.locator(`a[href="/bookings/${historyTail}"]`).waitFor();
      console.log("REAL_WEB_PERSONAL_HISTORY_CONTINUATION_OK",viewport.width);
     }
     const hub=page.getByRole("region",{name:"Мои покупки"});
     const panel=hub.getByRole("region",{name:"Мои заказы консультаций"});
     await panel.getByRole("button",{name:"Проверить заказы консультаций"}).click();
     if(index===0){
      const upcoming=page.getByRole("region",{name:"Предстоящие записи"}),later=upcoming.locator("a[href='/bookings/"+booking+"']");
      assert.equal(await later.count(),0);
      await upcoming.getByRole("button",{name:"Показать следующие записи"}).click();await later.waitFor();
      await later.locator("xpath=..").getByText("Оплата подтверждена").waitFor();
      const target=panel.locator("a[href='/bookings/"+booking+"']");
      await target.waitFor();const paid=target.locator("xpath=..");
      await paid.getByText("Оплата подтверждена").waitFor();
      await paid.getByText("Фискальный чек в APGIC не подтверждён.").waitFor();
      assert.equal(await panel.locator("li").count(),2);
      await target.click();await page.getByRole("region",{name:"Подтверждённое состояние записи"}).getByText("Запись подтверждена",{exact:true}).waitFor();
      await page.goto(tlsBase+"/personal");await panel.getByRole("button",{name:"Проверить заказы консультаций"}).click();await target.waitFor();
      await install(buyers[1]);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
      await panel.getByRole("button",{name:"Проверить заказы консультаций"}).click();await panel.getByText("Заказов консультаций нет.").waitFor();assert.equal(await target.count(),0);
     }else{
      await panel.getByText("Заказов консультаций нет.").waitFor();assert.equal(await panel.getByRole("link",{name:"Открыть исходную запись"}).count(),0);
      await page.goto(tlsBase+"/bookings/"+booking);await page.getByText("Запись не найдена или не принадлежит вашему аккаунту.").waitFor();
     }
     console.log("REAL_WEB_CONSULTATION_PURCHASE_HISTORY_OK",index,viewport.width);
    }finally{await context.close()}
   }
   console.log("REAL_NATIVE_CONSULTATION_PURCHASE_HISTORY_OK",index);
  }
 }finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(resolve=>web.once("exit",resolve));await new Promise(resolve=>proxy.close(resolve));rmSync(temp,{recursive:true,force:true})}
