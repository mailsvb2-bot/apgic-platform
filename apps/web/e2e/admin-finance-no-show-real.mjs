// Optional real browser proof, only against the isolated signed PostgreSQL fixture.
import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
const api=process.env.APGIC_NO_SHOW_HISTORY_ORIGIN;
const cookie=process.env.APGIC_NO_SHOW_HISTORY_COOKIE;
const cursor="a3000000-0000-0000-0000-000000000100";
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
assert.match(cookie??"",/^__Host-apgic_session=/);
assert.match(cursor??"",/^[0-9a-f-]{36}$/);
const web=await startOwnedNext({api,readyPath:"/admin",prefix:"apg-no-show-history-tls-"});
const {tlsBase}=web;
try {
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try {
  for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
   const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
   try{
    await context.addCookies([{name:"__Host-apgic_session",value:cookie.slice(cookie.indexOf("=")+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
    const page=await context.newPage();let writes=0,after=[];
    page.on("request",r=>{
     const u=new URL(r.url());
     if(u.pathname.startsWith("/v1/")&&r.method()!=="GET")writes++;
     if(u.pathname==="/v1/admin/finance"&&r.method()==="GET")after.push([u.searchParams.get("days"),u.searchParams.get("no_show_after")]);
    });
    await page.goto(tlsBase+"/admin");
    await page.getByRole("button",{name:"Финансы",exact:true}).click();
    const panel=page.getByRole("region",{name:"Финансовая аналитика"});
    const history=panel.getByRole("heading",{name:"Неявки: финансовая проверка"}).locator("..");
    await history.getByText("Заказов в доступной истории: 103. Страница 1; показано 100.").waitFor();
    assert.equal(await history.locator("tbody tr").count(),100);
    assert.ok(await history.getByRole("button",{name:"Предыдущая страница неявок"}).isDisabled());
    await history.getByRole("button",{name:"Следующая страница неявок"}).click();
    await history.getByText("Заказов в доступной истории: 103. Страница 2; показано 3.").waitFor();
    assert.equal(await history.locator("tbody tr").count(),3);
    await history.getByText("a3000000-0000-0000-0000-000000000103",{exact:true}).waitFor();
    assert.equal(await history.getByText("Возврат недоступен",{exact:true}).count(),3);
    assert.ok(await history.getByRole("button",{name:"Следующая страница неявок"}).isDisabled());
    await history.getByRole("button",{name:"Предыдущая страница неявок"}).click();
    await history.getByText("Заказов в доступной истории: 103. Страница 1; показано 100.").waitFor();
    await history.getByRole("button",{name:"Следующая страница неявок"}).click();
    await history.getByText("Заказов в доступной истории: 103. Страница 2; показано 3.").waitFor();
    await panel.getByLabel("Период").selectOption("7");
    await history.getByText("Заказов в доступной истории: 103. Страница 1; показано 100.").waitFor();
    assert.deepEqual(after,[["30",null],["30",cursor],["30",null],["30",cursor],["7",null]]);
    assert.equal(writes,0);
    console.log("REAL_SIGNED_NO_SHOW_HISTORY_PAGING_OK",viewport.width);
   }finally{await context.close()}
  }
 }finally{await browser.close()}
}finally{await web.close();}
