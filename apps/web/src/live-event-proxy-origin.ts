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
