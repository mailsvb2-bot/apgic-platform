// Optional local end-to-end harness for the isolated signed PostgreSQL fixture.
// Invoked only by TestSignedSpecialistFinanceHistoryJourney with explicit
// APGIC_RUN_SPECIALIST_FINANCE_BROWSER=1, never against a deployed API.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {specialistFinanceReportCSV} from "../../../packages/contracts/src/specialist-finance-report.ts";
import {readNativeSpecialistFinanceReport,readNativeSpecialistFinanceHistory} from "../../mobile/src/native-specialist-finance-history.ts";
const api=process.env.APGIC_SPECIALIST_HISTORY_TEST_ORIGIN;
const buyers=JSON.parse(process.env.APGIC_SPECIALIST_HISTORY_TEST_PEOPLE||"[]");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
assert.equal(buyers.length,2);
const port=43378,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43379";
const temp=mkdtempSync(join(tmpdir(),"apg-specialist-finance-tls-"));
const cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{
 const upstream=request(base+req.url,{method:req.method,headers:req.headers},result=>{res.writeHead(result.statusCode??502,result.headers);result.pipe(res)});
 upstream.on("error",()=>{res.writeHead(502);res.end()});req.pipe(upstream);
});
await new Promise(resolve=>proxy.listen(43379,"127.0.0.1",resolve));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try {
 let ready=false;
 for(let i=0;i<80;i++){try{if((await fetch(base+"/specialist")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready,"Next production application did not start");
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 const order="00000000-0000-0000-0000-0000000f4450",expected=process.env.APGIC_SPECIALIST_HISTORY_EXPECTED,from=process.env.APGIC_SPECIALIST_REPORT_FROM,until=process.env.APGIC_SPECIALIST_REPORT_UNTIL;
 assert.match(from??"",/^\d{4}-\d{2}-\d{2}$/);assert.match(until??"",/^\d{4}-\d{2}-\d{2}$/);
 for(const [index,buyer] of buyers.entries()){
   const native=await readNativeSpecialistFinanceHistory({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,"",()=>true);
   assert.equal(native.identity_id,buyer.identity);
   const item=native.items.find(row=>row.status.order_id===order);
   if(index===0){
    assert.ok(item);assert.equal(item.status.payout_status,expected);
    assert.deepEqual(new Set(item.notices.map(n=>n.purpose)), new Set(["FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST",expected==="PROVIDER_PAID_OUT"?"FINANCE_PAYOUT_CONFIRMED_SPECIALIST":"FINANCE_PAYOUT_REVIEW_SPECIALIST"]));
    assert.ok(item.notices.every(n=>n.delivery_status==="TRANSPORT_NOT_CONFIGURED"));
    assert.ok(item.settlement_confirmed_at);assert.equal(Boolean(item.payout_confirmed_at),expected==="PROVIDER_PAID_OUT");
   }else assert.equal(item,undefined);
   const report=await readNativeSpecialistFinanceReport({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,from,until,()=>true);
   assert.equal(report.identity_id,buyer.identity);
   const csv=specialistFinanceReportCSV(report);
   if(index===0){assert.ok(csv.includes(order));assert.ok(csv.includes('"'+expected+'"'));if(expected==="PROVIDER_PAID_OUT")assert.ok(csv.includes('"PROVIDER_PAID_OUT","18000"'));else assert.ok(csv.includes('"BLOCKED","","","PAYOUT_BANK_FINAL_STATUS_CONFLICT"'));}
   else assert.ok(!csv.includes(order));
   console.log("REAL_NATIVE_SPECIALIST_REPORT_OK",expected,index);
   for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
     const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
     try{
       const split=buyer.cookie.indexOf("=");
       await context.addCookies([{name:buyer.cookie.slice(0,split),value:buyer.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
       const page=await context.newPage();await page.goto(tlsBase+"/specialist");
       await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Расчёты и выплаты"}).click();
       const panel=page.getByRole("region",{name:"История расчётов по консультациям"});
       await panel.getByRole("status").waitFor();
       if(index===0){
        const row=panel.getByRole("listitem").filter({has:page.getByRole("heading",{name:"Заказ "+order})});
        await row.getByText("Не подтверждён. История расчёта не является фискальным чеком.").waitFor();
        if(expected==="PROVIDER_PAID_OUT"){
         await row.getByText("Провайдер подтвердил выплату",{exact:false}).waitFor();
         await row.getByText("Выплата подтверждена провайдером",{exact:true}).waitFor();
         await row.getByText("Провайдер выплатил специалисту").waitFor();
        }else{
         await row.getByText("Банк сообщил противоречивые окончательные статусы выплаты.",{exact:false}).waitFor();
         assert.equal(await row.getByText("Провайдер подтвердил выплату",{exact:false}).count(),0);
         assert.equal(await row.getByText("Выплата подтверждена провайдером",{exact:true}).count(),0);
         await row.getByText("Противоречивые банковские сведения: требуется сверка",{exact:true}).waitFor();
        }
       }else assert.equal(await panel.getByRole("heading",{name:"Заказ "+order}).count(),0);
       if(index===0)await panel.getByText(/Внешняя доставка не подключена/).first().waitFor();
       const exportPanel=panel.getByRole("region",{name:"Выгрузка отчёта по консультациям"});
       await exportPanel.getByLabel("С даты UTC",{exact:true}).fill(from);
       await exportPanel.getByLabel("До даты UTC (не включая)",{exact:true}).fill(until);
       const downloadEvent=page.waitForEvent("download");
       await exportPanel.getByRole("button",{name:"Скачать CSV"}).click();
       const download=await downloadEvent;assert.equal(download.suggestedFilename(),"apgic-consultations-"+from+"-"+until+".csv");
       const text=readFileSync(await download.path(),"utf8");
       if(index===0){assert.ok(text.includes(order));assert.ok(text.includes('"'+expected+'"'));if(expected==="PROVIDER_PAID_OUT")assert.ok(text.includes('"PROVIDER_PAID_OUT","18000"'));else assert.ok(text.includes('"BLOCKED","","","PAYOUT_BANK_FINAL_STATUS_CONFLICT"'));}
       else assert.ok(!text.includes(order));
       assert.ok(!text.includes("CI-terminal")&&!text.includes("bank/settled"));
       if(index===0){
        const foreignCookie=buyers[1].cookie;
        const split=foreignCookie.indexOf("=");
        await context.addCookies([{name:foreignCookie.slice(0,split),value:foreignCookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
        await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
        await panel.getByRole("heading",{name:"Заказ "+order}).waitFor({state:"detached"});
        await panel.getByRole("button",{name:"Обновить историю"}).click();
        await panel.getByText("Нет консультационных заказов на этой странице.").waitFor();
       }
       console.log("REAL_WEB_SPECIALIST_REPORT_OK",expected,index,viewport.width);
       console.log("REAL_WEB_SPECIALIST_HISTORY_OK",expected,index,viewport.width);
     }finally{await context.close()}
   }
   console.log("REAL_NATIVE_SPECIALIST_HISTORY_OK",expected,index);
 }
 }finally{await browser.close()}
}finally {web.kill("SIGTERM");if(web.exitCode===null)await new Promise(resolve=>web.once("exit",resolve));await new Promise(resolve=>proxy.close(resolve));rmSync(temp,{recursive:true,force:true})}
