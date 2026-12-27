import {livePurchaseDetailPath,requireLivePurchaseDetail} from "../../../packages/contracts/src/live-event-purchase-history.ts";
import {readPersonalBookingScope,readPersonalSessionJSON,type PersonalSession} from "./client-personal-session.ts";
export async function readNativeLivePurchaseDetail(session:PersonalSession,identity:string,hold:string,current:()=>boolean,send:typeof fetch=fetch){
 const path=livePurchaseDetailPath(hold);
 const before=await readPersonalBookingScope(session,current,send);
 if(before.identity_id!==identity)throw new Error("LIVE_PURCHASE_SESSION_CHANGED");
 const controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  const result=await Promise.race([readPersonalSessionJSON(session,path,{headers:{"X-Live-Identity":identity},signal:controller.signal},current,send),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("LIVE_PURCHASE_UNAVAILABLE"));},5000);})]);
  if(result.status===401||result.status===403)throw new Error("LIVE_PURCHASE_SESSION_CHANGED");
  if(!result.ok)throw new Error("LIVE_PURCHASE_UNAVAILABLE");
  const detail=requireLivePurchaseDetail(result.value,identity,hold);
  const after=await readPersonalBookingScope(session,current,send);
  if(!current()||after.identity_id!==identity)throw new Error("LIVE_PURCHASE_SESSION_CHANGED");
  return detail;
 }finally{if(timer!==undefined)clearTimeout(timer);}
}
