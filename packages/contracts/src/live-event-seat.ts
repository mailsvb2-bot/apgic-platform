import {formatFinanceMinor} from "./finance-money.ts";
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export const validLiveSeatID=(v:unknown):v is string=>typeof v==="string"&&uuid.test(v);
import type {LiveEventSeatState,LiveEventSeatReadback} from "./generated/apgic-v1";
export type LiveSeatHold=LiveEventSeatState;
export type LiveSeatReadback=LiveEventSeatReadback;
export function liveSeatPath(eventID:string){if(!validLiveSeatID(eventID))throw new Error("LIVE_SEAT_INVALID");return "/v1/live-events/"+encodeURIComponent(eventID)+"/seat-hold";}
export function requireLiveSeatReadback(raw:unknown,eventID:string,identity?:string):LiveSeatReadback{
 const invalid=()=>new Error("LIVE_SEAT_INVALID");
 if(!raw||typeof raw!=="object")throw invalid();
 const page=raw as Partial<LiveSeatReadback>;
 if(page.event_id!==eventID||!validLiveSeatID(page.event_id)||!validLiveSeatID(page.identity_id)||page.hold===undefined)throw invalid();
 if(identity!==undefined&&page.identity_id!==identity)throw new Error("LIVE_SEAT_SESSION_CHANGED");
 const hold=page.hold;
 if(hold!==null&&(!validLiveSeatID(hold.id)||hold.event_id!==eventID||!validLiveSeatID(hold.product_id)
    ||!Number.isSafeInteger(hold.price_minor)||hold.price_minor<=0||hold.currency!=="RUB"||hold.payment_available!==false
    ||!["ACTIVE","EXPIRED","CANCELLED","CONSUMED"].includes(hold.state)
    ||typeof hold.expires_at!=="string"||!Number.isFinite(Date.parse(hold.expires_at))
    ||!["NOT_STARTED","CAPTURED","AWAITING_CONFIRMATION","FAILED","UNKNOWN"].includes(hold.payment_status)
    ||!["NONE","REQUESTED","SENT","PENDING","AMBIGUOUS","SUCCEEDED","FAILED_TERMINAL","UNKNOWN"].includes(hold.refund_status)
    ||(hold.state==="CONSUMED"&&hold.payment_status!=="CAPTURED")
    ||(hold.refund_status!=="NONE"&&hold.payment_status!=="CAPTURED")))throw invalid();
 return page as LiveSeatReadback;
}
export function liveSeatCanReserve(hold:LiveSeatHold|null):boolean{
 return !hold||((hold.state==="EXPIRED"||hold.state==="CANCELLED")&&(hold.payment_status==="NOT_STARTED"||hold.payment_status==="FAILED"||(hold.payment_status==="CAPTURED"&&hold.refund_status==="SUCCEEDED")));
}
export function liveSeatCanCancel(hold:LiveSeatHold|null):boolean{
 return hold?.state==="ACTIVE"&&hold.payment_status!=="CAPTURED"&&hold.refund_status==="NONE";
}
export function liveSeatLines(hold:LiveSeatHold):string[]{
 const time=new Date(hold.expires_at).toLocaleString("ru-RU");
 const state={ACTIVE:"Временный резерв до "+time,CONSUMED:"Резерв использован",EXPIRED:"Срок резерва истёк",CANCELLED:"Резерв снят"}[hold.state];
 const payment={NOT_STARTED:"Оплата не начата",CAPTURED:"Оплата подтверждена банком",AWAITING_CONFIRMATION:"Ожидает подтверждения банка. Повторная оплата заблокирована",FAILED:"Оплата не выполнена",UNKNOWN:"Статус оплаты уточняется. Повторная оплата заблокирована"}[hold.payment_status];
 const refund={NONE:"",REQUESTED:"Полный возврат запрошен; банковское исполнение не подтверждено",SENT:"Запрос возврата направлен; банковское исполнение не подтверждено",PENDING:"Возврат ожидает банка",AMBIGUOUS:"Статус возврата уточняется",SUCCEEDED:"Возврат подтверждён банком",FAILED_TERMINAL:"Возврат не исполнен",UNKNOWN:"Возврат не подтверждён"}[hold.refund_status];
 return [formatFinanceMinor(hold.price_minor,hold.currency)+" · исходная стоимость",state+". "+payment+".",...(refund?[refund+"."]:[])];
}

// POST's canonical receipt is an original reservation, not the current
// payment projection (its payment/refund fields are intentionally omitted).
function sameSeatEpisode(a:LiveSeatHold,b:LiveSeatHold){
 return a.id===b.id&&a.event_id===b.event_id&&a.product_id===b.product_id&&a.price_minor===b.price_minor&&a.currency===b.currency&&a.expires_at===b.expires_at;
}
export function sameLiveSeatBasis(a:LiveSeatHold|null,b:LiveSeatHold|null){
 return a===null||b===null?a===b:sameSeatEpisode(a,b)&&a.state===b.state&&a.payment_status===b.payment_status&&a.refund_status===b.refund_status;
}
export async function changeLiveSeat(
 basis:LiveSeatReadback,kind:"RESERVE"|"CANCEL",current:()=>boolean,
 read:()=>Promise<LiveSeatReadback>,write:()=>Promise<unknown>
):Promise<{readback:LiveSeatReadback;confirmed:boolean}>{
 const ensure=()=>{if(!current())throw new Error("LIVE_SEAT_SESSION_CHANGED");};
 const scoped=async()=>{ensure();const value=await read();ensure();return requireLiveSeatReadback(value,basis.event_id,basis.identity_id);};
 const before=await scoped();
 if(!sameLiveSeatBasis(basis.hold,before.hold)||!(kind==="RESERVE"?liveSeatCanReserve(before.hold):liveSeatCanCancel(before.hold)))return {readback:before,confirmed:false};
 let receipt:unknown;
 try{ensure();receipt=await write();}
 catch(cause){
  ensure();
  if(cause instanceof Error&&(cause.message==="LIVE_SEAT_SESSION_CHANGED"||[401,403].includes((cause as Error&{status?:number}).status??0)))throw cause;
  // Ambiguous response: read-only recovery, never a repeated mutation.
 }
 const after=await scoped(),hold=after.hold;
 if(kind==="CANCEL"){
  // A later hold on another device must never be treated as cancellation
  // of the selected episode (or be cancelled by an automatic retry).
  return {readback:after,confirmed:!!hold&&!!before.hold&&sameSeatEpisode(hold,before.hold)&&hold.state==="CANCELLED"};
 }
 // Only a valid receipt for the exact newly reserved episode can certify
 // this particular request. Without it, display current state only.
 const initial=receipt as Partial<LiveSeatHold>|null|undefined;
 const confirmed=!!hold&&!!initial&&typeof initial==="object"&&initial.state==="ACTIVE"&&initial.payment_available===false&&hold.state==="ACTIVE"&&(!before.hold||before.hold.id!==hold.id)&&sameSeatEpisode(hold,initial as LiveSeatHold);
 return {readback:after,confirmed};
}
