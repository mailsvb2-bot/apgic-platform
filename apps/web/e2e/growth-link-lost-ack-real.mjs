import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";

const api=process.env.APGIC_GROWTH_LOST_ACK_ORIGIN;
const fixtures=JSON.parse(process.env.APGIC_GROWTH_LOST_ACK_FIXTURES||"null");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:[1-9]\d*$/);
assert.deepEqual(fixtures.map(f=>f.width),[390,1440]);
const web=await startOwnedNext({api,readyPath:"/specialist/growth",prefix:"apg-growth-lost-ack-"});
const {tlsBase}=web;
try {
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try {
  for(const f of fixtures){
   const context=await browser.newContext({viewport:{width:f.width,height:900},ignoreHTTPSErrors:true});
   try{
    await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
    const split=f.owner.indexOf("=");assert.ok(split>0);
    await context.addCookies([{name:f.owner.slice(0,split),value:f.owner.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
    const page=await context.newPage();
    let issueWrites=0,historyReads=0,revokeWrites=0,issued;
    await page.route(url=>url.pathname==="/v1/specialist/growth-links",async route=>{
     if(route.request().method()==="POST"){
      issueWrites++;
      assert.deepEqual(route.request().postDataJSON(),{offer_id:f.offer_id});
      // Let the real signed API commit before losing the response.
      const res=await route.fetch({maxRedirects:0});
      assert.equal(res.status(),201);
      issued=await res.json();
      assert.equal(issued.offer_id,f.offer_id);
      assert.equal(issued.state,"ACTIVE");
      assert.equal(issued.source,"SPECIALIST_SOURCED");
      assert.match(issued.id,/^[0-9a-f-]{36}$/);
      assert.match(issued.path,/^\/g\/g1\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$/);
      assert.equal(issued.path,"/g/"+issued.token);
      return route.abort("connectionreset");
     }
     assert.equal(route.request().method(),"GET");
     historyReads++;
     return route.continue();
    });
    await page.goto(tlsBase+"/specialist/growth");
    await page.getByText("Вы ещё не создавали ссылок.",{exact:true}).waitFor();
    await page.getByRole("button",{name:"Получить ссылку для предложения"}).click();
    await page.getByRole("status").filter({hasText:"действующая ссылка подтверждена сервером"}).waitFor();
    assert.ok(issued);
    assert.equal(issueWrites,1);
    assert.ok(historyReads>=2);
    const link=page.locator(`a[href="${issued.path}"]`);
    await link.waitFor();
    assert.equal(await link.count(),1);

    // A single anonymous synthetic first-party touch uses only the loopback
    // canonical API. This creates no ad, payment, real contact or outside traffic.
    const touch=await fetch(api+"/v1/growth/touches",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({token:issued.token}),redirect:"manual"});
    assert.equal(touch.status,200);
    const observation=await touch.json();
    assert.equal(observation.link_id,issued.id);
    assert.equal(observation.offer_id,f.offer_id);
    assert.equal(observation.idempotent,false);

    const revokePath="/v1/specialist/growth-links/"+issued.id+"/revoke";
    await page.route(url=>url.pathname===revokePath,async route=>{
     assert.equal(route.request().method(),"POST");
     revokeWrites++;
     const res=await route.fetch({maxRedirects:0});
     assert.equal(res.status(),200);
     assert.deepEqual(await res.json(),{state:"REVOKED"});
     return route.abort("connectionreset");
    });
    const readCount=historyReads;
    await page.getByRole("button",{name:"Отозвать"}).click();
    await page.getByRole("status").filter({hasText:"сервер подтвердил, что ссылка отозвана"}).waitFor();
    await page.getByRole("region",{name:"Мои ссылки распространения"}).getByText(/^Статус: Отозвана ·/).waitFor();
    assert.equal(await link.count(),0);
    assert.equal(await page.getByRole("button",{name:"Поделиться"}).count(),0);
    assert.equal(await page.getByRole("button",{name:"Скопировать ссылку"}).count(),0);
    assert.equal(revokeWrites,1);
    assert.equal(issueWrites,1);
    assert.ok(historyReads>readCount);
    const report=page.getByRole("region",{name:"Результаты привлечения"});
    await report.getByText("Переходов: 1 · Запросов: 0 · Подтверждено: 0",{exact:true}).waitFor();
    await report.getByText(/Оплаченных заказов: 0/).waitFor();

    const read=await fetch(api+"/v1/specialist/growth-links",{headers:{Cookie:f.owner},cache:"no-store",redirect:"manual"});
    assert.equal(read.status,200);
    const history=await read.json();
    assert.equal(history.links.length,1);
    assert.equal(history.links[0].id,issued.id);
    assert.equal(history.links[0].offer_id,f.offer_id);
    assert.equal(history.links[0].state,"REVOKED");
    assert.equal(history.links[0].token,undefined);
    assert.equal(history.links[0].path,undefined);
    console.log("REAL_WEB_GROWTH_LOST_ACK_OWNER_OK",f.width);
   }finally{await context.close()}
  }
 }finally{await browser.close()}
}finally{await web.close()}
