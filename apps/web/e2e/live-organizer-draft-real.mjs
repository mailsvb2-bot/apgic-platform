import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
const api=process.env.APGIC_ORGANIZER_DRAFT_ORIGIN,fixture=JSON.parse(process.env.APGIC_ORGANIZER_DRAFT_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const port=19449,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:19450";
const temp=mkdtempSync(join(tmpdir(),"apg-organizer-draft-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(19450,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/organization/live-events")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const cookie=fixture.owner,split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();await page.goto(tlsBase+"/organization/live-events");
   const title="Synthetic draft receipt "+width,description="Ordinary description "+width;
   const create=page.getByRole("button",{name:"Создать черновик",exact:true});
   await page.getByLabel("Название",{exact:true}).fill(title);
   await page.getByLabel("Описание",{exact:true}).fill(description);
   await page.locator("form.live-form select").first().selectOption("GROUP");
   await page.getByLabel("Начало",{exact:true}).fill(new Date(Date.now()+24*60*60*1000).toISOString().slice(0,16));
   await page.getByLabel("Мест",{exact:true}).fill("17");
   const keys=[],bodies=[];let reads=0,eventID="";
   await page.route(url=>url.pathname===`/v1/organizations/${fixture.org}/live-events/owner-v1`,async route=>{
    const req=route.request(),url=new URL(req.url());
    if(req.method()==="POST"){
     keys.push(req.headers()["idempotency-key"]);bodies.push(req.postData());
     const response=await route.fetch();assert.equal(response.status(),201);
     const row=await response.json();assert.equal(row.title,title);assert.equal(row.state,"DRAFT");
     if(eventID)assert.equal(row.id,eventID);else eventID=row.id;
     // Unknown receipt: actual committed POST is lost on mobile. Desktop
     // receives receipt but the first selected read is temporarily unavailable.
     if(width===390&&keys.length===1)return route.abort("failed");
     return route.fulfill({response});
    }
    if(url.searchParams.get("selected")===eventID&&eventID){reads++;if(width===1440&&reads===1)return route.fulfill({status:503,body:"{}"});}
    return route.continue();
   });
   await create.click();
   const verify=page.getByRole("button",{name:"Проверить создание черновика",exact:true});
   await verify.waitFor();
   await page.getByText("Сохранение черновика не подтверждено. Проверьте тот же запрос; новый черновик пока не создаётся.",{exact:true}).waitFor();
   assert.equal(await create.isEnabled(),false);assert.equal(await page.getByLabel("Название",{exact:true}).isEnabled(),false);
   assert.equal(await page.getByLabel("Название",{exact:true}).inputValue(),title);
   assert.equal(await page.getByText(`Черновик «${title}» создан и сохранён.`,{exact:true}).count(),0);
   await verify.click();
   await page.getByText(`Черновик «${title}» создан и сохранён.`,{exact:true}).waitFor();
   const card=page.locator("li.live-event-card").filter({has:page.locator(`a[href="/live-events/${eventID}"]`)});
   await card.getByRole("heading",{name:title,exact:true}).waitFor();
   assert.equal(await page.getByLabel("Название",{exact:true}).inputValue(),"");
   assert.equal(await page.getByLabel("Описание",{exact:true}).inputValue(),"");
   assert.equal(await verify.count(),0);assert.equal(keys.length,width===390?2:1);assert.equal(reads,width===390?1:2);
   if(width===390){assert.equal(keys[0],keys[1]);assert.equal(bodies[0],bodies[1]);}
   await page.getByRole("button",{name:"Вернуться к списку мероприятий",exact:true}).click();
   await card.waitFor();assert.equal(await card.count(),1);
   console.log("REAL_WEB_ORGANIZER_DRAFT_RECEIPT_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
