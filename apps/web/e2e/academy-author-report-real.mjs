import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";

const api=process.env.APGIC_ACADEMY_REPORT_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_REPORT_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const web=await startOwnedNext({api,readyPath:"/academy",prefix:"apg-report-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 async function session(width,cookie,work){
  const c=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{const setCookie=async value=>{const split=value.indexOf("=");await c.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(cookie);
   await work(await c.newPage(),setCookie);
  }finally{await c.close()}
 }

 try{for(const width of [390,1440]){
  await session(width,f.author,async(p,setCookie)=>{
   await p.goto(tlsBase+"/academy");
   const metric=p.getByRole("button",{name:/Зачислений на курсы/});
   await metric.getByText("1",{exact:true}).waitFor();
   assert.match(await metric.innerText(),/Все курсы/);
   await p.getByRole("button",{name:"Ученики и продажи"}).click();
   const reports=p.getByRole("region",{name:"Результаты обучения и подтверждённые оплаты"});
   await reports.getByText(/Всего курсов: 101 · Зачислений всего: 1 · Завершений всего: 1/).waitFor();
   assert.equal(await reports.getByRole("heading",{name:"Oldest completed teaching course"}).count(),0);
   const resp=p.waitForResponse(r=>new URL(r.url()).pathname==="/v1/academy/author/report"&&new URL(r.url()).searchParams.has("after"));
   await reports.getByRole("button",{name:"Следующие результаты"}).click();
   const response=await resp;assert.equal(response.status(),200);assert.equal(response.request().headers()["x-academy-identity"],f.authorID);
   assert.equal((await response.json()).courses[0].course_id,f.oldest);
   await reports.getByRole("heading",{name:"Oldest completed teaching course"}).waitFor();
   await reports.getByText(/Зачислено: 1 · Завершили: 1/).waitFor();
   await reports.getByRole("button",{name:"Предыдущие результаты"}).click();
   await reports.getByRole("heading",{name:"Recent teaching draft 100"}).waitFor();
   assert.equal(await reports.getByRole("heading",{name:"Oldest completed teaching course"}).count(),0);
   await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await reports.getByRole("heading",{name:"Foreign teaching course"}).waitFor();
   await reports.getByText(/Всего курсов: 1 · Зачислений всего: 0 · Завершений всего: 0/).waitFor();
   assert.equal(await reports.getByRole("heading",{name:"Recent teaching draft 100"}).count(),0);
  });
  await session(width,f.author,async(p,setCookie)=>{
   await p.goto(tlsBase+"/specialist");
   await p.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Курсы и ученики"}).click();
   const workspace=p.locator("#specialist-academy");
   await workspace.getByText("Зачислено: 1",{exact:true}).waitFor();
   await workspace.getByText("Завершили: 1",{exact:true}).waitFor();
   await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await workspace.getByText("Foreign teaching course",{exact:true}).waitFor();
   await workspace.getByText("Зачислено: 0",{exact:true}).waitFor();
   assert.equal(await workspace.getByText("Recent teaching draft 100",{exact:true}).count(),0);
  });
  console.log("REAL_WEB_ACADEMY_AUTHOR_REPORT_OK",width);
 }}finally{await browser.close()}
}finally{await web.close();}
