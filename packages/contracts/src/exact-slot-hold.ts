import type {SlotHold} from "./generated/apgic-v1.ts";
const uuid=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i;
const slot=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}-slot-[0-9]{8}T[0-9]{4}Z$/i;
export type ExactHoldSelection={owner:string;intent:string;slot:string;offer:string};
export type ExactHoldReceipt=SlotHold&{help_intent_id:string;offer_id:string};
export function exactHoldSelection(owner:string,intent:string,slotID:string,offer:string):ExactHoldSelection{
 if(![owner,intent,offer].every(x=>uuid.test(x))||!slot.test(slotID))throw Error("Выбранное время или предложение не подтверждены.");
 return {owner,intent,slot:slotID,offer};
}
export function requireExactHoldReceipt(value:unknown,selection:ExactHoldSelection):ExactHoldReceipt{
 const r=value as ExactHoldReceipt|null;
 if(!r||!uuid.test(r.id)||!uuid.test(r.booking_id)||r.client_identity_id!==selection.owner||r.help_intent_id!==selection.intent||
  r.slot_id!==selection.slot||r.offer_id!==selection.offer||r.state!=="ACTIVE"||r.booking_state!=="HELD"||
  !(Date.parse(r.expires_at)>Date.now())||r.reason_code!=="BOOK_HOLD_ACQUIRED")throw Error("Резерв не подтверждён.");
 return r;
}
export class ExactHoldUnconfirmed extends Error{
 constructor(){super("Резерв не подтверждён. Проверьте то же время без повторного бронирования.");}
}
type Request=(path:string,body:unknown,headers:Record<string,string>)=>Promise<unknown>;
export async function confirmExactHold(selection:ExactHoldSelection,request:Request,current:()=>boolean,readOnly=false):Promise<ExactHoldReceipt>{
 const s=exactHoldSelection(selection.owner,selection.intent,selection.slot,selection.offer);
 const path="/v1/slot-holds/confirmed-request",body={help_intent_id:s.intent,slot_id:s.slot,offer_id:s.offer},headers={"X-Booking-Identity":s.owner};
 const ensure=()=>{if(!current())throw Error("Сеанс записи изменился.");};
 ensure();
 const read=async()=>{try{return await request(path+"?"+new URLSearchParams(body),undefined,headers);}catch(error){
  ensure();
  if([401,403,409].includes((error as {status?:number}|null)?.status??0))throw error;
  throw new ExactHoldUnconfirmed();
 }};
 const verifyRead=async()=>{const result=await read();ensure();try{return requireExactHoldReceipt(result,s)}catch{throw new ExactHoldUnconfirmed();}};
 if(readOnly)return verifyRead();
 try{
  const result=await request(path,body,headers);ensure();
  return requireExactHoldReceipt(result,s);
 }catch(error){
  ensure();
  const code=(error as {status?:number}|null)?.status;
  if(typeof code==="number"&&code>=400&&code<500&&code!==408&&code!==429)throw error;
  return verifyRead();
 }
}
