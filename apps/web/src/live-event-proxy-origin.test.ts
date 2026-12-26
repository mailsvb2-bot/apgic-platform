import {test} from "node:test";
import assert from "node:assert/strict";
import {liveEventProxyOrigin} from "./live-event-proxy-origin.ts";
test("same-origin browser event mutation is fenced before internal API forwarding",()=>{
 const target=new URL("http://127.0.0.1:43131/v1/live-events/event/seat-hold");
 assert.equal(liveEventProxyOrigin("https://apgic.ru","apgic.ru",target),"http://127.0.0.1:43131");
 assert.equal(liveEventProxyOrigin("https://127.0.0.1:43366","127.0.0.1:43366",target),target.origin);
 assert.equal(liveEventProxyOrigin("http://127.0.0.1:43110","127.0.0.1:43110",target),target.origin);
 assert.equal(liveEventProxyOrigin(null,null,target),null);
 for(const origin of ["https://attacker.example","null","https://apgic.ru.attacker.example","http://apgic.ru","https://name@apgic.ru","https://apgic.ru/path","https://apgic.ru?x=y","https://apgic.ru, https://attacker.example"])assert.throws(()=>liveEventProxyOrigin(origin,"apgic.ru",target),/LIVE_ORIGIN_INVALID/);
});
