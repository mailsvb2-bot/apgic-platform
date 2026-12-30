import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";

const api=process.env.APGIC_PERSONAL_REQUEST_ORIGIN,f=JSON.parse(process.env.APGIC_PERSONAL_REQUEST_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
import {readPersonalRequestPage} from "../../mobile/src/client-personal-session.ts";
import {parseClientPersonalView,mergeRequestPage} from "../../../packages/contracts/src/client-personal.ts";
const session={baseURL:api,sessionCookie:f.owner};
const response=await fetch(api+"/v1/client/personal",{headers:{Cookie:f.owner,"X-Client-Personal-Identity":f.ownerID}});assert.ok(response.ok);
const view=parseClientPersonalView(await response.json());assert.equal(view.requests.length,10);assert.ok(view.next_request_cursor);
const first=await readPersonalRequestPage(session,f.ownerID,"",()=>true);
const tail=await readPersonalRequestPage(session,f.ownerID,first.next_cursor,()=>true);
assert.equal(tail.items.length,3);assert.equal(mergeRequestPage(view,tail,view.next_request_cursor).requests.length,13);
await assert.rejects(readPersonalRequestPage({baseURL:api,sessionCookie:f.foreign},f.ownerID,first.next_cursor,()=>true),e=>e.status===403);
const foreignFirst=await readPersonalRequestPage({baseURL:api,sessionCookie:f.foreign},f.foreignID,"",()=>true);assert.ok(foreignFirst.next_cursor);
console.log("REAL_SIGNED_NATIVE_PERSONAL_REQUEST_HISTORY_OK");
const port=43403,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:43404";
const temp=mkdtempSync(join(tmpdir(),"apg-request-history-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(43404,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/personal")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 async function session(width,cookie,work){
  const c=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{const setCookie=async value=>{const split=value.indexOf("=");await c.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(cookie);
   await work(await c.newPage(),setCookie);
  }finally{await c.close()}
 }
 try{for(const width of [390,1440]){
  await session(width,f.owner,async(p,setCookie)=>{
   await p.goto(tlsBase+"/personal");const list=p.getByRole("region",{name:"Ваши запросы"});
   await list.getByRole("button",{name:"Показать более ранние запросы"}).waitFor();
   assert.equal(await list.locator("li").count(),10);assert.equal(await list.getByText("career",{exact:true}).count(),0);
   let requests=0,stale=width===1440;
   await p.route(u=>u.pathname==="/v1/client/personal/requests/confirmed-owner",async route=>{
    requests++;assert.equal(route.request().method(),"GET");assert.equal(route.request().headers()["x-client-personal-identity"],f.ownerID);
    if(stale){stale=false;const foreignAnchor=new URL(route.request().url());foreignAnchor.searchParams.set("after",foreignFirst.next_cursor);const denied=await route.fetch({url:foreignAnchor.toString()});assert.equal(denied.status(),409);await route.fulfill({response:denied});return;}
    await route.continue();
   });
   await list.getByRole("button",{name:"Показать более ранние запросы"}).click();
   if(width===1440){await p.getByText("Запросы изменились. Список обновлён с начала.",{exact:true}).waitFor();assert.equal(await list.locator("li").count(),10);await list.getByRole("button",{name:"Показать более ранние запросы"}).click();}
   await list.getByText("career",{exact:true}).waitFor();assert.equal(await list.locator("li").count(),13);assert.equal(requests,width===1440?3:1);
   assert.equal(await list.getByText("synthetic private raw text",{exact:false}).count(),0);
   await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await list.getByText("career",{exact:true}).waitFor({state:"detached"});
   await list.getByText("relationships",{exact:true}).first().waitFor();
   assert.equal(await list.locator("li").count(),10);assert.equal(await list.getByText("career",{exact:true}).count(),0);
  });console.log("REAL_WEB_PERSONAL_REQUEST_HISTORY_OK",width);
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
