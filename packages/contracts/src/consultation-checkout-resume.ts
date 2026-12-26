import type {OrderStatus} from "./generated/apgic-v1.ts";

const uuid=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
type HoldScope={id:string;booking_id:string;booking_state:string;expires_at:string};
type ResumeOption={resume_created?:boolean;resume_order_id?:string;method_code:string;amount_minor:number;currency:string;execution_owner:string;apgic_accepts_funds:boolean};

// A pending aggregate payment is not permission to start a new bank attempt.
// The existing immutable order and its still-unclaimed canonical attempt are
// both required; unknown/older API projections cannot authorize a continuation.
export function isResumableConsultationOrder(hold:HoldScope,order:OrderStatus|null,now=Date.now()):boolean{
 return hold.booking_state==="PENDING_PAYMENT"&&Date.parse(hold.expires_at)>now&&
  !!order&&order.booking_id===hold.booking_id&&uuid.test(order.order_id)&&
  order.booking_state==="PENDING_PAYMENT"&&order.payment_state==="PENDING_PROVIDER"&&
  order.payment_attempt_state==="CREATED"&&order.refund_state===undefined&&
  order.provider_id==="TBANK"&&order.payment_method==="BANK_CARD"&&
  order.currency==="RUB"&&Number.isSafeInteger(order.amount_minor)&&order.amount_minor>0;
}
export function matchesConsultationResumeOption(hold:HoldScope,order:OrderStatus|null,option:ResumeOption):boolean{
 return isResumableConsultationOrder(hold,order)&&!!order&&!!option&&
  option.resume_created===true&&option.resume_order_id===order.order_id&&
  option.method_code===order.payment_method&&option.amount_minor===order.amount_minor&&
  option.currency===order.currency&&option.execution_owner==="EXTERNAL_PROVIDER"&&option.apgic_accepts_funds===false;
}
export function matchesConsultationCheckoutResult(hold:HoldScope,option:ResumeOption,value:unknown):boolean{
 if(!value||typeof value!=="object")return false;
 const r=value as Record<string,unknown>;
 return r.hold_id===hold.id&&r.booking_id===hold.booking_id&&r.amount_minor===option.amount_minor&&
  r.currency===option.currency&&r.method_code===option.method_code&&r.apgic_accepts_funds===false&&
  r.execution_owner==="EXTERNAL_PROVIDER"&&typeof r.order_id==="string"&&uuid.test(r.order_id)&&
  (option.resume_created!==true||(r.order_id===option.resume_order_id&&r.provider_id==="TBANK"));
}
