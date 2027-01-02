import {consultationPurchasesPath,consultationPurchaseExactPath,requireConsultationPurchasePage,requireConsultationPurchaseExact,type ConsultationPurchasePage,type ConsultationPurchaseEntry} from "../../../packages/contracts/src/client-personal.ts";
import {readPersonalSessionJSON,type PersonalSession} from "./client-personal-session.ts";
async function readPurchaseJSON(session:PersonalSession,identity:string,path:string,current:()=>boolean,send:typeof fetch):Promise<unknown>{
 const controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  const result=await Promise.race([
   readPersonalSessionJSON(session,path,{method:"GET",redirect:"error",headers:{"X-Consultation-Purchase-Identity":identity},signal:controller.signal},current,send),
   new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(Error("CONSULTATION_PURCHASE_UNAVAILABLE"));},8000);})
  ]);
  if(!current())throw Error("CONSULTATION_PURCHASE_SESSION_CHANGED");
  if(result.status===401||result.status===403)throw Error("CONSULTATION_PURCHASE_SESSION_CHANGED");
  if(result.status===404)throw Error("CONSULTATION_PURCHASE_CURSOR_NOT_FOUND");
  if(!result.ok)throw Error("CONSULTATION_PURCHASE_UNAVAILABLE");
  return result.value;
 }finally{if(timer!==undefined)clearTimeout(timer);controller.abort();}
}

export async function readNativeConsultationPurchases(session:PersonalSession,identity:string,after:string,current:()=>boolean,send:typeof fetch=fetch):Promise<ConsultationPurchasePage>{
 return requireConsultationPurchasePage(await readPurchaseJSON(session,identity,consultationPurchasesPath(after),current,send),identity);
}
export async function readNativeConsultationPurchaseExact(session:PersonalSession,identity:string,bookingID:string,current:()=>boolean,send:typeof fetch=fetch):Promise<ConsultationPurchaseEntry|null>{
 return requireConsultationPurchaseExact(await readPurchaseJSON(session,identity,consultationPurchaseExactPath(bookingID),current,send),identity,bookingID);
}
