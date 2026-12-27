import {test} from "node:test";
import assert from "node:assert/strict";
import {liveEventProxyOrigin,consultationPackageProxyMutation} from "./live-event-proxy-origin.ts";
test("same-origin browser event mutation is fenced before internal API forwarding",()=>{
 const target=new URL("http://127.0.0.1:43131/v1/live-events/event/seat-hold");
 assert.equal(liveEventProxyOrigin("https://apgic.ru","apgic.ru",target),"http://127.0.0.1:43131");
 assert.equal(liveEventProxyOrigin("https://127.0.0.1:43366","127.0.0.1:43366",target),target.origin);
 assert.equal(liveEventProxyOrigin("http://127.0.0.1:43110","127.0.0.1:43110",target),target.origin);
 assert.equal(liveEventProxyOrigin(null,null,target),null);
 for(const origin of ["https://attacker.example","null","https://apgic.ru.attacker.example","http://apgic.ru","https://name@apgic.ru","https://apgic.ru/path","https://apgic.ru?x=y","https://apgic.ru, https://attacker.example"])assert.throws(()=>liveEventProxyOrigin(origin,"apgic.ru",target),/LIVE_ORIGIN_INVALID/);
});

test("package Origin normalization only selects exact canonical mutation routes",()=>{
 const id="00000000-0000-4000-8000-000000000001",base=["client","personal","consultation-packages"],org=["organizations",id,"products",id,"consultation-package-terms"];
 assert.equal(consultationPackageProxyMutation("POST",[...base,id,"preparation"]),true);assert.equal(consultationPackageProxyMutation("DELETE",[...base,"preparations",id]),true);assert.equal(consultationPackageProxyMutation("POST",org),true);
 for(const [method,path] of [["GET",[...base,id,"preparation"]],["POST",[...base,"preparations",id]],["DELETE",[...base,id,"preparation"]],["POST",[...base,"bad","preparation"]],["POST",[...org,"extra"]],["POST",[...base,id,"checkout"]]] as const)assert.equal(consultationPackageProxyMutation(method,[...path]),false);
});
