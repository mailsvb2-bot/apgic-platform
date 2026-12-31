import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";

const api=process.env.APGIC_ACADEMY_REPORT_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_REPORT_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const port=19461,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:19462";
const temp=mkdtempSync(join(tmpdir(),"apg-report-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(19462,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/academy")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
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
}finally{web.kill("SIGTERM");await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true});}
