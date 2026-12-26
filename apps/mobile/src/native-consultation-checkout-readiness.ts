import {readPersonalBookingScope,readPersonalSessionJSON,type PersonalSession} from "./client-personal-session.ts";
import {consultationCheckoutReadinessPath,requireConsultationCheckoutReadiness} from "../../../packages/contracts/src/consultation-checkout-readiness.ts";
export async function readNativeConsultationCheckoutReadiness(session:PersonalSession,identity:string,after:string,current:()=>boolean,send:typeof fetch=fetch,timeoutMS=8000){
 const owner=async()=>{const scope=await readPersonalBookingScope(session,current,send,timeoutMS);if(!current()||scope.identity_id!==identity)throw new Error("CONSULTATION_READINESS_SESSION_CHANGED")};
 await owner();const controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  const fresh=await Promise.race([(async()=>{
   const r=await readPersonalSessionJSON(session,consultationCheckoutReadinessPath(after),{method:"GET",signal:controller.signal,headers:{"X-Specialist-Identity":identity}},current,send);
   if(r.status===401||r.status===403)throw new Error("CONSULTATION_READINESS_SESSION_CHANGED");
   if(!r.ok)throw new Error("CONSULTATION_READINESS_UNAVAILABLE");
   return requireConsultationCheckoutReadiness(r.value,identity);
  })(),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("CONSULTATION_READINESS_TIMEOUT"))},timeoutMS)})]);
  await owner();return fresh;
 }finally{if(timer!==undefined)clearTimeout(timer)}
}
