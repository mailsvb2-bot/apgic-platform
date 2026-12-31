// The same-origin Next API proxy terminates the public origin and calls the
// existing local APGIC API. Do not forward the public Origin unchanged: the
// backend compares against its internal Host. Never normalize a foreign
// browser origin into trusted local ingress.
export function liveEventProxyOrigin(origin:string|null,publicHost:string|null,target:URL):string|null{
 if(origin===null)return null;
 if(!publicHost||origin==="null"||origin.includes(","))throw new Error("LIVE_ORIGIN_INVALID");
 let source:URL;
 try{source=new URL(origin)}catch{throw new Error("LIVE_ORIGIN_INVALID")}
 const local=source.protocol==="http:"&&source.hostname==="127.0.0.1";
 if((source.protocol!=="https:"&&!local)||source.username||source.password||source.pathname!=="/"||source.search||source.hash||source.host.toLowerCase()!==publicHost.toLowerCase())throw new Error("LIVE_ORIGIN_INVALID");
 return target.origin;
}

// Package preparation uses the same backend Origin-vs-Host check as live
// events. Select only the three canonical mutation shapes, never a prefix.
const packageUUID=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
// Organizer draft creation predates the /live-events/* route family. The
// exact legacy and owner-fenced POST both require the same origin normalization.
export function liveOrganizerProxyMutation(method:string,path:string[]):boolean{
 return method==="POST"&&(path.length===3||(path.length===4&&path[3]==="owner-v1"))&&path[0]==="organizations"&&packageUUID.test(path[1])&&path[2]==="live-events";
}
export function consultationPackageProxyMutation(method:string,path:string[]):boolean{
 if(path.length!==5)return false;
 if(path[0]==="organizations"&&packageUUID.test(path[1])&&path[2]==="products"&&packageUUID.test(path[3])&&path[4]==="consultation-package-terms")return method==="POST";
 if(path[0]!=="client"||path[1]!=="personal"||path[2]!=="consultation-packages")return false;
 return method==="POST"&&packageUUID.test(path[3])&&path[4]==="preparation"||method==="DELETE"&&path[3]==="preparations"&&packageUUID.test(path[4]);
}

// Only the existing canonical unused-specialist-slot editor is exposed via
// PATCH on the public Next proxy; native/product PATCH owners stay separate.
export function specialistSlotProxyPatch(method:string,path:string[]):boolean{
 return method==="PATCH"&&path.length===3&&path[0]==="specialist"&&path[1]==="slots"&&packageUUID.test(path[2]);
}

// Exact historical-order and free-version enrollments are signed mutations, not checkout.
export function academyPurchaseEnrollmentProxyMutation(method:string,path:string[]):boolean{
 return method==="POST"&&path.length===4&&path[0]==="academy"&&path[1]==="courses"&&packageUUID.test(path[2])&&(path[3]==="enroll-purchase"||path[3]==="enroll-free");
}

// Organization workspace versioned aliases share the canonical owner, and
// require the same-origin browser normalization before a signed mutation.
export function organizationWorkspaceProxyMutation(method:string,path:string[]):boolean{
 if(method!=="POST"||path[0]!=="organizations"||path.at(-1)!=="workspace-v1")return false;
 if(path.length===2)return true;
 if(!packageUUID.test(path[1]))return false;
 if(path.length===4)return path[2]==="directions"||path[2]==="products";
 return path.length===6&&packageUUID.test(path[3])&&((path[2]==="directions"&&path[4]==="archive")||(path[2]==="products"&&path[4]==="publish"));
}

// Exact direct reservation uses the same canonical browser origin boundary.
export function exactSlotHoldProxyMutation(method:string,path:string[]):boolean{
 return method==="POST"&&path.length===2&&path[0]==="slot-holds"&&path[1]==="confirmed-request";
}
