// Optional local end-to-end harness for the isolated signed PostgreSQL fixture.
// Invoked only by TestSignedSpecialistFinanceHistoryJourney with explicit
// APGIC_RUN_SPECIALIST_FINANCE_BROWSER=1, never against a deployed API.
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {specialistFinanceReportCSV} from "../../../packages/contracts/src/specialist-finance-report.ts";
import {describeRevenueAssurance} from "../../../packages/contracts/src/finance-order-status.ts";
import {readNativeSpecialistFinanceReport,readNativeSpecialistFinanceHistory} from "../../mobile/src/native-specialist-finance-history.ts";
const api=process.env.APGIC_SPECIALIST_HISTORY_TEST_ORIGIN;
const buyers=JSON.parse(process.env.APGIC_SPECIALIST_HISTORY_TEST_PEOPLE||"[]");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
assert.equal(buyers.length,2);
const web=await startOwnedNext({api,readyPath:"/specialist",prefix:"apg-specialist-finance-tls-"});
const {tlsBase}=web;
try{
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
        const assurance=describeRevenueAssurance(item.status);
        assert.equal(item.status.revenue_assurance,"BLOCK");
        assert.equal(assurance,expected==="PROVIDER_PAID_OUT"
         ?"Финансовая цепочка ещё не подтверждена сверкой."
         :"Не все финансовые подтверждения получены.");
        await row.getByText(assurance,{exact:true}).waitFor();
        const detail=await context.newPage();
        try{
         await detail.goto(tlsBase+"/orders/"+order+"/finance");
         const finance=detail.getByRole("region",{name:"Финансовый статус заказа"});
         await finance.getByRole("button",{name:"Проверить расчёт и выплату"}).click();
         await finance.getByText(assurance,{exact:true}).waitFor();
        }finally{await detail.close()}
        console.log("REAL_WEB_FINANCE_ASSURANCE_OK",expected,viewport.width);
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
}finally{await web.close();}
