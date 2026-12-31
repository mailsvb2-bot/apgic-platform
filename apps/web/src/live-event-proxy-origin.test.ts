import {test} from "node:test";
import assert from "node:assert/strict";
import {liveEventProxyOrigin,liveOrganizerProxyMutation,consultationPackageProxyMutation,specialistSlotProxyPatch,academyPurchaseEnrollmentProxyMutation,exactSlotHoldProxyMutation} from "./live-event-proxy-origin.ts";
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

test("specialist calendar PATCH exposes only the exact existing UUID slot route",()=>{
 const id="00000000-0000-4000-8000-000000000001";
 assert.equal(specialistSlotProxyPatch("PATCH",["specialist","slots",id]),true);
 for(const [method,path] of [["POST",["specialist","slots",id]],["DELETE",["specialist","slots",id]],["PATCH",["specialist","slots","bad"]],["PATCH",["specialist","slots",id,"extra"]],["PATCH",["products",id,"commercial-owner"]],["PATCH",["mobile","installations",id,"push-endpoint"]]] as const)assert.equal(specialistSlotProxyPatch(method,[...path]),false);
 const target=new URL("http://127.0.0.1:43131/v1/specialist/slots/"+id);
 assert.equal(liveEventProxyOrigin("https://apgic.ru","apgic.ru",target),target.origin);
 assert.throws(()=>liveEventProxyOrigin("https://other.example","apgic.ru",target),/LIVE_ORIGIN_INVALID/);
});

test("organizer draft Origin normalization covers only exact create routes",()=>{
 const id="00000000-0000-4000-8000-000000000001",path=["organizations",id,"live-events"];
 assert.equal(liveOrganizerProxyMutation("POST",path),true);
 assert.equal(liveOrganizerProxyMutation("POST",[...path,"owner-v1"]),true);
 for(const [method,p] of [["GET",path],["DELETE",path],["POST",["organizations","bad","live-events"]],["POST",[...path,"other"]],["POST",[...path,"owner-v1","extra"]]] as const)assert.equal(liveOrganizerProxyMutation(method,[...p]),false);
});


test("Academy enrollment proxy accepts only dedicated exact conditional POSTs",()=>{
 const id="00000000-0000-4000-8000-000000000001",base=["academy","courses",id];
 assert.equal(academyPurchaseEnrollmentProxyMutation("POST",[...base,"enroll-purchase"]),true);
 assert.equal(academyPurchaseEnrollmentProxyMutation("POST",[...base,"enroll-free"]),true);
 const target=new URL("http://127.0.0.1:43131/v1/academy/courses/"+id+"/enroll-free");
 assert.equal(liveEventProxyOrigin("https://apgic.ru","apgic.ru",target),target.origin);
 assert.throws(()=>liveEventProxyOrigin("https://other.example","apgic.ru",target),/LIVE_ORIGIN_INVALID/);
 for(const [method,path] of [["GET",[...base,"enroll-purchase"]],["GET",[...base,"enroll-free"]],["POST",[...base,"enroll-free","extra"]],["POST",["academy","courses","bad","enroll-free"]],["POST",[...base,"enroll"]],["POST",[...base,"checkout"]],["POST",[...base,"enroll-purchase","extra"]],["POST",["academy","courses","bad","enroll-purchase"]]] as const)assert.equal(academyPurchaseEnrollmentProxyMutation(method,[...path]),false);
});

test("only exact direct hold POST selects canonical browser origin admission",()=>{
 assert.equal(exactSlotHoldProxyMutation("POST",["slot-holds","confirmed-request"]),true);
 for(const [method,path] of [["GET",["slot-holds","confirmed-request"]],["POST",["slot-holds"]],["POST",["slot-holds","confirmed-request","extra"]]] as const)assert.equal(exactSlotHoldProxyMutation(method,[...path]),false);
});
