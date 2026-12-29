// Optional real browser proof, only against the isolated signed PostgreSQL fixture.
import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
const api=process.env.APGIC_FINANCE_QUEUE_TEST_ORIGIN;
const cookie=process.env.APGIC_FINANCE_QUEUE_TEST_COOKIE;
const cursor=process.env.APGIC_FINANCE_QUEUE_TEST_CURSOR;
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
assert.match(cookie??"",/^__Host-apgic_session=/);
assert.match(cursor??"",/^[0-9a-f-]{36}$/);
const base="http://127.0.0.1:43386", tlsBase="https://127.0.0.1:43387";
const temp=mkdtempSync(join(tmpdir(),"apg-finance-queue-tls-")), cert=join(temp,"cert.pem"), key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{
 const upstream=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});
 upstream.on("error",()=>{res.writeHead(502);res.end()});req.pipe(upstream);
});
await new Promise(r=>proxy.listen(43387,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port","43386"],{
 cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try {
 let ready=false;
 for(let i=0;i<80;i++){try{if((await fetch(base+"/finance/operations")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}
 assert.ok(ready);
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
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
