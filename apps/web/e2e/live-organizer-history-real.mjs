import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
const api=process.env.APGIC_ORGANIZER_HISTORY_ORIGIN,fixture=JSON.parse(process.env.APGIC_ORGANIZER_HISTORY_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const port=43411,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43412";
const temp=mkdtempSync(join(tmpdir(),"apg-organizer-history-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43412,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/organization/live-events")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try {
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();await page.goto(tlsBase+"/organization/live-events");
   const cards=page.locator("li.live-event-card"),card=id=>cards.filter({has:page.locator('a[href="/live-events/'+id+'"]')});
   await cards.first().waitFor();assert.equal(await cards.count(),50);
   const seen=new Set();let pageNo=1;
   while(true){
    const links=await cards.locator("h3 a").evaluateAll(els=>els.map(e=>e.getAttribute("href")));
    for(const item of links){assert.ok(!seen.has(item));seen.add(item)}
    const next=page.getByRole("button",{name:"Следующие мероприятия"});
    if(!await next.count())break;
    await next.click();pageNo++;await page.getByText("Страница "+pageNo,{exact:true}).waitFor();await cards.first().waitFor();
   }
   assert.equal(seen.size,253);assert.equal(pageNo,6);assert.equal(await cards.count(),3);
   await card(fixture.tail).getByText("CANCELLED",{exact:true}).waitFor();
   const cancel=card(width===390?fixture.cancelPhone:fixture.cancelDesktop);
   await cancel.getByRole("button",{name:"Посещаемость",exact:true}).click();
   await cancel.getByText("Подтверждённых данных об участии пока нет.",{exact:true}).waitFor();
   await cancel.getByText("Текущих не отменённых регистраций: 0.",{exact:true}).waitFor();
   await cancel.getByText("Всего зарегистрировавшихся (сохранённые записи): 0.",{exact:true}).waitFor();
   await cancel.getByRole("button",{name:"Отменить мероприятие",exact:true}).click();
   await cancel.getByText("CANCELLED",{exact:true}).waitFor();
   assert.equal(await cancel.getByRole("button",{name:"Отменить мероприятие",exact:true}).count(),0);
   await page.getByRole("button",{name:"Предыдущие мероприятия"}).click();
   await page.getByText("Страница 5",{exact:true}).waitFor();await cards.first().waitFor();assert.equal(await cards.count(),50);
   await setCookie(fixture.other);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await card(fixture.foreignEvent).waitFor();assert.equal(await cards.count(),width===390?1:2);assert.equal(await card(fixture.tail).count(),0);
   await page.getByLabel("Название",{exact:true}).fill("Synthetic newly created organizer event "+width);
   await page.getByLabel("Начало",{exact:true}).fill(new Date(Date.now()+24*60*60*1000).toISOString().slice(0,16));
   await page.getByRole("button",{name:"Создать черновик"}).click();
   await page.getByRole("heading",{name:"Synthetic newly created organizer event "+width,exact:true}).waitFor();
   await page.getByRole("button",{name:"Вернуться к списку мероприятий"}).click();await card(fixture.foreignEvent).waitFor();
   assert.equal(await cards.count(),width===390?2:3);
   console.log("REAL_WEB_ORGANIZER_ALL_253_AND_EXACT_TAIL_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
