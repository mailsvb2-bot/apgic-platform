import {consultationPurchasesPath,requireConsultationPurchasePage,type ConsultationPurchasePage} from "../../../packages/contracts/src/client-personal.ts";
import {readPersonalSessionJSON,type PersonalSession} from "./client-personal-session.ts";
export async function readNativeConsultationPurchases(session:PersonalSession,identity:string,after:string,current:()=>boolean,send:typeof fetch=fetch):Promise<ConsultationPurchasePage>{
 const controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  const result=await Promise.race([
   readPersonalSessionJSON(session,consultationPurchasesPath(after),{method:"GET",headers:{"X-Consultation-Purchase-Identity":identity},signal:controller.signal},current,send),
   new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(Error("CONSULTATION_PURCHASE_UNAVAILABLE"));},8000);})
  ]);
  if(!current())throw Error("CONSULTATION_PURCHASE_SESSION_CHANGED");
  if(result.status===401||result.status===403)throw Error("CONSULTATION_PURCHASE_SESSION_CHANGED");
  if(result.status===404)throw Error("CONSULTATION_PURCHASE_CURSOR_NOT_FOUND");
  if(!result.ok)throw Error("CONSULTATION_PURCHASE_UNAVAILABLE");
  return requireConsultationPurchasePage(result.value,identity);
 }finally{if(timer!==undefined)clearTimeout(timer);controller.abort();}
}
