import assert from "node:assert/strict";
import {readdirSync,readFileSync} from "node:fs";
import test from "node:test";

test("every signed real-browser fixture uses the owned dynamic-port harness",()=>{
 const e2e=new URL("../e2e/",import.meta.url);
 const fixtures=readdirSync(e2e).filter(name=>name.endsWith("-real.mjs"));
 assert.ok(fixtures.length>0,"signed browser fixtures must be present");
 for(const name of fixtures){
  const source=readFileSync(new URL(name,e2e),"utf8");
  assert.match(source,/from "\.\/owned-next-real-harness\.mjs"/,name);
  assert.match(source,/\bstartOwnedNext\(\{/,name);
  assert.doesNotMatch(source,/["']--port["']|\b(?:createServer|spawn|(?:proxy|server)\.listen)\s*\(/,name);
 }
});
