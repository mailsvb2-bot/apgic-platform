import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
const api=process.env.APGIC_ORGANIZER_ATTENDANCE_ORIGIN,fixture=JSON.parse(process.env.APGIC_ORGANIZER_ATTENDANCE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const port=43675,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43676";
const temp=mkdtempSync(join(tmpdir(),"apg-organizer-attendance-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43676,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/organization/live-events")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try {
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);
   let writes=0;await context.route("**/*",route=>{const req=route.request();if(new URL(req.url()).origin!==tlsBase)return route.abort();if(req.url().includes("/v1/")&&req.method()!=="GET")writes++;return route.continue()});
   const page=await context.newPage();await page.goto(tlsBase+"/organization/live-events");
   const cards=page.locator("li.live-event-card"),card=id=>cards.filter({has:page.locator('a[href="/live-events/'+id+'"]')});
   const expectText=async(locator,text)=>locator.getByText(text,{exact:true}).waitFor();
   const confirmed=card(fixture.verified),transport=card(fixture.transport),unknown=card(fixture.unknown);
   await confirmed.getByRole("button",{name:"Посещаемость",exact:true}).click();
   await expectText(confirmed,"Участие подтверждено медиасервисом: 1.");
   await expectText(confirmed,"Текущих не отменённых регистраций: 0.");
   await expectText(confirmed,"Всего зарегистрировавшихся (сохранённые записи): 1.");
   await transport.getByRole("button",{name:"Посещаемость",exact:true}).click();
   await expectText(transport,"Есть только подтверждённые события подключения: 1. Участие медиасервисом не подтверждено.");
   await expectText(transport,"Текущих не отменённых регистраций: 1.");
   await expectText(transport,"Всего зарегистрировавшихся (сохранённые записи): 1.");
   await unknown.getByRole("button",{name:"Посещаемость",exact:true}).click();
   await expectText(unknown,"Подтверждённых данных об участии пока нет.");
   await expectText(unknown,"Текущих не отменённых регистраций: 0.");
   await expectText(unknown,"Всего зарегистрировавшихся (сохранённые записи): 0.");
   assert.equal(writes,0);
   await setCookie(fixture.other);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await page.getByText("Пока нет сохранённых мероприятий.",{exact:true}).waitFor();assert.equal(await confirmed.count(),0);assert.equal(await transport.count(),0);assert.equal(await unknown.count(),0);
   console.log("REAL_WEB_ORGANIZER_ATTENDANCE_THREE_EVIDENCE_STATES_READ_ONLY_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
