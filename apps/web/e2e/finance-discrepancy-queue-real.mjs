// Optional real browser proof, only against the isolated signed PostgreSQL fixture.
import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
const api=process.env.APGIC_FINANCE_QUEUE_TEST_ORIGIN;
const cookie=process.env.APGIC_FINANCE_QUEUE_TEST_COOKIE;
const cursor=process.env.APGIC_FINANCE_QUEUE_TEST_CURSOR;
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
assert.match(cookie??"",/^__Host-apgic_session=/);
assert.match(cursor??"",/^[0-9a-f-]{36}$/);
const web=await startOwnedNext({api,readyPath:"/finance/operations",prefix:"apg-finance-queue-tls-"});
const {tlsBase}=web;
try {
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try {
  for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
   const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
   try{
    await context.addCookies([{name:"__Host-apgic_session",value:cookie.slice(cookie.indexOf("=")+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
    const page=await context.newPage();let writes=0,after=[];
    page.on("request",r=>{if(r.url().includes("/v1/finance/operations/discrepancies")){if(r.method()!=="GET")writes++;else after.push(new URL(r.url()).searchParams.get("after"))}});
    await page.goto(tlsBase+"/finance/operations");
    await page.getByText("Всего открытых расхождений на момент чтения: 103. На странице: 100.").waitFor();
    assert.equal(await page.getByLabel("Расхождение",{exact:true}).locator("option").count(),101);
    await page.getByRole("button",{name:"Следующая страница"}).click();
    await page.getByText("Всего открытых расхождений на момент чтения: 103. На странице: 3.").waitFor();
    const select=page.getByLabel("Расхождение",{exact:true});
    const options=await select.locator("option").evaluateAll(rows=>rows.map(r=>r.value));
    assert.equal(options.length,4);assert.ok(!options.includes(cursor));
    await select.selectOption(options[3]);
    assert.ok(await page.getByRole("button",{name:"В начало очереди"}).isDisabled());
    await select.selectOption("");
    await page.getByRole("button",{name:"В начало очереди"}).click();
    await page.getByText("Всего открытых расхождений на момент чтения: 103. На странице: 100.").waitFor();
    assert.deepEqual(after,[null,cursor,null]);assert.equal(writes,0);
    console.log("REAL_SIGNED_FINANCE_QUEUE_PAGING_OK",viewport.width);
   }finally{await context.close()}
  }
 }finally{await browser.close()}
}finally{await web.close();}
