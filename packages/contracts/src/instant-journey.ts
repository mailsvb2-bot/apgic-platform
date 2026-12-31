import {requireOwnedBookingStatus,requireOwnedOrderForBooking} from "./booking-status.ts";
import type {BookingStatus,OrderStatus} from "./generated/apgic-v1.ts";
import {validHold,type Hold} from "./client-waitlist.ts";
export type InstantConfig={baseURL:string;sessionCookie?:string};
export type InstantDispatchState="UNFILLED"|"OFFERED"|"ACCEPTED"|"DECLINED"|"EXPIRED"|"CANCELLED"|"INVALIDATED";
type NextAction="WAIT_SPECIALIST_RESPONSE"|"PAY_REAL_PROVIDER_REQUIRED"|"RETRY_OR_BOOK_LATER";
export type InstantDispatch={id:string;request_key:string;client_identity_id:string;help_intent_id:string;specialist_identity_id?:string;offer_id?:string;topic_id?:string;price_minor?:number;currency?:string;state:InstantDispatchState;next_action:NextAction;room_ready:false;expires_at?:string};
export type InstantSpecialistDispatch=Pick<InstantDispatch,"id"|"state"|"topic_id"|"price_minor"|"currency"|"expires_at"|"next_action"|"room_ready">;
export type InstantPresence={specialist_identity_id:string;offer_id?:string;state:"OFFLINE"|"AVAILABLE_NOW"|"OFFERED"|"RESERVED"|"IN_CONSULTATION"|"COOLDOWN";available_until?:string;version:number};
export type InstantSpecialistOffer={id:string;product_id:string;topic_id:string;price_minor:number;currency:string;state:string};
export type InstantHandoffSlot={id:string;starts_at:string;ends_at:string};
export type InstantFulfillment={dispatch_id:string;dispatch_state:InstantDispatchState;booking_id?:string;booking_state?:BookingStatus["state"];payment_verified:boolean;next_action:"AWAIT_CANONICAL_R2_BOOKING"|"AWAIT_VERIFIED_PROVIDER_PAYMENT"|"USE_R3_BOOKING_ACCESS_GATE"|"RETRY_OR_BOOK_LATER";room_ready:false};
export type InstantClientView={dispatch:InstantDispatch;fulfillment:InstantFulfillment|null;booking:BookingStatus|null;hold:Hold|null;order:OrderStatus|null;slots:InstantHandoffSlot[];mayOpenConsultation:boolean};
export type InstantSpecialistView={presence:InstantPresence;offers:InstantSpecialistOffer[];inbox:InstantSpecialistDispatch[]};
const uuid=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
export const instantUUID=(value:unknown):value is string=>typeof value==="string"&&uuid.test(value);
const states=new Set(["UNFILLED","OFFERED","ACCEPTED","DECLINED","EXPIRED","CANCELLED","INVALIDATED"]);
const bookingStates=new Set(["HELD","PENDING_PAYMENT","CONFIRMED","CANCELLED","EXPIRED","COMPLETED","NO_SHOW"]);
const timestamp=(x:unknown):x is string=>typeof x==="string"&&Number.isFinite(Date.parse(x));
const nonempty=(x:unknown):x is string=>typeof x==="string"&&x.trim().length>0;
const money=(value:unknown)=>Number.isSafeInteger(value)&&Number(value)>0;
const validNext=(state:unknown,next:unknown)=>next===(state==="OFFERED"?"WAIT_SPECIALIST_RESPONSE":state==="ACCEPTED"?"PAY_REAL_PROVIDER_REQUIRED":"RETRY_OR_BOOK_LATER");
export function instantActive(state:unknown){return state==="OFFERED"||state==="ACCEPTED";}
export function instantBookingLive(booking:BookingStatus|null|undefined){return !!booking&&["HELD","PENDING_PAYMENT","CONFIRMED"].includes(booking.state);}
function verifyQuote(d:Partial<InstantDispatch>){
 if(!d||!instantUUID(d.id)||!states.has(d.state??"")||d.room_ready!==false||!validNext(d.state,d.next_action)||
  (d.price_minor!==undefined&&(!money(d.price_minor)||d.currency!=="RUB"))||
  (d.expires_at!==undefined&&!timestamp(d.expires_at))||
  (instantActive(d.state)&&(!nonempty(d.topic_id)||!money(d.price_minor)||d.currency!=="RUB"||!timestamp(d.expires_at))))
  throw Error("DUTY_QUOTE_INVALID");
}
export function verifyInstantDispatch(value:unknown,expected?:Pick<InstantDispatch,"id"|"request_key"|"client_identity_id"|"help_intent_id">):InstantDispatch{
 const d=value as InstantDispatch;verifyQuote(d);
 if(!instantUUID(d.request_key)||!instantUUID(d.client_identity_id)||!instantUUID(d.help_intent_id)||
  (instantActive(d.state)&&(!instantUUID(d.specialist_identity_id)||!instantUUID(d.offer_id)))||
  (expected&&(d.id!==expected.id||d.request_key!==expected.request_key||d.client_identity_id!==expected.client_identity_id||d.help_intent_id!==expected.help_intent_id)))
  throw Error("DUTY_CLIENT_SCOPE_INVALID");
 return d;
}
export function verifyInstantSpecialistDispatch(value:unknown,id?:string):InstantSpecialistDispatch{
 const d=value as InstantSpecialistDispatch;verifyQuote(d);
 if((id&&d.id!==id)||"client_identity_id" in d||"help_intent_id" in d||"request_key" in d||"free_text" in d)throw Error("DUTY_SPECIALIST_PRIVACY_INVALID");
 return d;
}
export function verifyInstantFulfillment(value:unknown,id:string):InstantFulfillment{
 const f=value as InstantFulfillment;
 if(!f||f.dispatch_id!==id||!states.has(f.dispatch_state)||f.room_ready!==false||typeof f.payment_verified!=="boolean")throw Error("DUTY_FULFILLMENT_INVALID");
 if(f.booking_id!==undefined){
  if(!instantUUID(f.booking_id)||!bookingStates.has(f.booking_state??"")||
   (f.payment_verified?(f.booking_state!=="CONFIRMED"||f.next_action!=="USE_R3_BOOKING_ACCESS_GATE"):f.next_action!=="AWAIT_VERIFIED_PROVIDER_PAYMENT"))throw Error("DUTY_FULFILLMENT_INVALID");
 }else if(f.booking_state!==undefined||f.payment_verified||f.next_action!==(f.dispatch_state==="ACCEPTED"?"AWAIT_CANONICAL_R2_BOOKING":"RETRY_OR_BOOK_LATER"))throw Error("DUTY_FULFILLMENT_INVALID");
 return f;
}
export class InstantAPIError extends Error{status:number;code:string;constructor(status:number,code:string,message:string){super(message);this.status=status;this.code=code;}}
export function instantSessionLost(e:unknown){return e instanceof InstantAPIError&&[401,403].includes(e.status)||e instanceof Error&&["BOOKING_SESSION_REQUIRED","ORDER_SESSION_REQUIRED","DUTY_CLIENT_SCOPE_INVALID","DUTY_SPECIALIST_PRIVACY_INVALID"].includes(e.message);}
export function requireInstantCurrent(current:()=>boolean){if(!current())throw Error("DUTY_CONTEXT_CHANGED");}
function apiOrigin(config:InstantConfig){
 const o=new URL(config.baseURL);
 if(o.username||o.password||o.search||o.hash||(o.pathname!=="/"&&o.pathname!=="")||
  !((o.protocol==="https:"&&["apgic.ru","www.apgic.ru"].includes(o.hostname)&&!o.port)||(o.protocol==="http:"&&["127.0.0.1","localhost"].includes(o.hostname))))throw Error("DUTY_ORIGIN_INVALID");
 return o.origin;
}
type Current=()=>boolean;const always=()=>true;
export async function instantJSON(config:InstantConfig,path:string,method="GET",body?:unknown,current:Current=always,send:typeof fetch=fetch):Promise<unknown>{
 requireInstantCurrent(current);
 const origin=apiOrigin(config);
 if(!/^\/v1\/(?:instant\/(?:request-key|active|presence|inbox|dispatches(?:\/[0-9a-f-]+(?:\/(?:fulfillment|handoff-slots|handoff|answer|cancel))?)?)|specialist\/offers|bookings\/[0-9a-f-]+(?:\/order)?|slot-holds\/[0-9a-f-]+)$/i.test(path))throw Error("DUTY_PATH_INVALID");
 const headers:Record<string,string>={"Content-Type":"application/json",Accept:"application/json"};
 if(config.sessionCookie)headers.Cookie=config.sessionCookie;
 const controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 try{return await Promise.race([
  (async()=>{const r=await send(origin+path,{method,headers,credentials:"include",cache:"no-store",signal:controller.signal,body:body===undefined?undefined:JSON.stringify(body)});
   requireInstantCurrent(current);const value=await r.json().catch(()=>({}));requireInstantCurrent(current);
   if(!r.ok)throw new InstantAPIError(r.status,typeof value?.code==="string"?value.code:"DUTY_UNAVAILABLE",typeof value?.message_safe==="string"?value.message_safe:"Сервис дежурства недоступен.");
   return value;})(),
  new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(Error("DUTY_TIMEOUT"));},8000);}),
 ]);}finally{if(timer!==undefined)clearTimeout(timer);}
}
const path=(id:string)=>{if(!instantUUID(id))throw Error("DUTY_ID_INVALID");return "/v1/instant/dispatches/"+id;};
export async function readActiveInstantDispatch(c:InstantConfig,current:Current=always,send:typeof fetch=fetch):Promise<InstantDispatch|null>{
 try{return verifyInstantDispatch(await instantJSON(c,"/v1/instant/active","GET",undefined,current,send));}catch(e){if(e instanceof InstantAPIError&&e.status===404)return null;throw e;}
}
export async function readInstantDispatch(previous:InstantDispatch,c:InstantConfig,current:Current=always,send:typeof fetch=fetch){return verifyInstantDispatch(await instantJSON(c,path(previous.id),"GET",undefined,current,send),previous);}
export async function getInstantRequestKey(c:InstantConfig,current:Current=always,send:typeof fetch=fetch){
 const result=await instantJSON(c,"/v1/instant/request-key","GET",undefined,current,send) as {request_key?:unknown};if(!instantUUID(result?.request_key))throw Error("DUTY_REQUEST_KEY_INVALID");return result.request_key;
}
export async function createInstantDispatch(intentID:string,key:string,c:InstantConfig,current:Current=always,send:typeof fetch=fetch){
 if(!instantUUID(intentID)||!instantUUID(key))throw Error("DUTY_REQUEST_INVALID");
 let result:InstantDispatch;
 try{result=verifyInstantDispatch(await instantJSON(c,"/v1/instant/dispatches","POST",{help_intent_id:intentID,request_key:key},current,send));}
 catch(e){requireInstantCurrent(current);if(instantSessionLost(e))throw e;const recovered=await readActiveInstantDispatch(c,current,send);if(!recovered||recovered.help_intent_id!==intentID||recovered.request_key!==key)throw e;result=recovered;}
 if(result.help_intent_id!==intentID||result.request_key!==key)throw Error("DUTY_REQUEST_RECEIPT_INVALID");return result;
}
async function readFulfillment(d:InstantDispatch,c:InstantConfig,current:Current,send:typeof fetch){
 const f=verifyInstantFulfillment(await instantJSON(c,path(d.id)+"/fulfillment","GET",undefined,current,send),d.id);if(f.dispatch_state!==d.state)throw Error("DUTY_STATE_CHANGED");return f;
}
async function readSlots(d:InstantDispatch,c:InstantConfig,current:Current,send:typeof fetch){
 const items=(await instantJSON(c,path(d.id)+"/handoff-slots","GET",undefined,current,send) as {slots?:unknown})?.slots;
 if(!Array.isArray(items)||items.length>20||!items.every(x=>x&&instantUUID(x.id)&&timestamp(x.starts_at)&&timestamp(x.ends_at)&&Date.parse(x.ends_at)>Date.parse(x.starts_at))||new Set(items.map(x=>x.id)).size!==items.length)throw Error("DUTY_SLOTS_INVALID");
 return items as InstantHandoffSlot[];
}
// Signed R6 and canonical R2 projections must agree. R6 never grants a room.
export async function loadInstantClientView(c:InstantConfig,previous:InstantDispatch|null,current:Current=always,send:typeof fetch=fetch):Promise<InstantClientView|null>{
 const d=previous?await readInstantDispatch(previous,c,current,send):await readActiveInstantDispatch(c,current,send);if(!d)return null;
 const view:InstantClientView={dispatch:d,fulfillment:null,booking:null,hold:null,order:null,slots:[],mayOpenConsultation:false};
 if(d.state==="OFFERED")return view;
 const f=await readFulfillment(d,c,current,send);view.fulfillment=f;
 if(!f.booking_id){if(d.state==="ACCEPTED")view.slots=await readSlots(d,c,current,send);return view;}
 const booking=requireOwnedBookingStatus(await instantJSON(c,"/v1/bookings/"+f.booking_id,"GET",undefined,current,send),f.booking_id);
 if(booking.state!==f.booking_state||!instantUUID(booking.hold_id))throw Error("DUTY_BOOKING_READBACK_INVALID");view.booking=booking;
 if(["HELD","PENDING_PAYMENT"].includes(booking.state)&&Date.parse(booking.hold_expires_at)>Date.now()){
  const hold=await instantJSON(c,"/v1/slot-holds/"+booking.hold_id,"GET",undefined,current,send);
  if(!validHold(hold)||hold.id!==booking.hold_id||hold.booking_id!==booking.booking_id||hold.booking_state!==booking.state||Date.parse(hold.expires_at)!==Date.parse(booking.hold_expires_at)||Date.parse(hold.expires_at)<=Date.now()||("client_identity_id" in hold&&hold.client_identity_id!==d.client_identity_id))throw Error("DUTY_HOLD_READBACK_INVALID");
  view.hold=hold;
 }
 if(f.payment_verified&&booking.state==="CONFIRMED"){
  try{const order=requireOwnedOrderForBooking(await instantJSON(c,"/v1/bookings/"+f.booking_id+"/order","GET",undefined,current,send),f.booking_id);
   if(order.booking_state!=="CONFIRMED"||order.payment_state!=="CAPTURED"||order.amount_minor!==d.price_minor||order.currency!==d.currency)throw Error("DUTY_ORDER_READBACK_INVALID");
   view.order=order;view.mayOpenConsultation=!order.refund_state;
  }catch(e){if(instantSessionLost(e))throw e;/* signed booking stays readable, R3 remains closed */}
 }
 return view;
}
export async function prepareInstantCanonicalBooking(d:InstantDispatch,slot:InstantHandoffSlot,c:InstantConfig,current:Current=always,send:typeof fetch=fetch){
 if(d.state!=="ACCEPTED"||!instantUUID(slot.id))throw Error("DUTY_HANDOFF_INVALID");
 let receipt:InstantFulfillment|null=null;
 try{receipt=verifyInstantFulfillment(await instantJSON(c,path(d.id)+"/handoff","POST",{slot_id:slot.id},current,send),d.id);}catch(e){requireInstantCurrent(current);if(instantSessionLost(e)||(e instanceof InstantAPIError&&e.status<500))throw e;}
 requireInstantCurrent(current);const view=await loadInstantClientView(c,d,current,send);
 if(!view?.booking||(receipt&&receipt.booking_id!==view.booking.booking_id)||Date.parse(view.booking.starts_at??"")!==Date.parse(slot.starts_at)||Date.parse(view.booking.ends_at??"")!==Date.parse(slot.ends_at))throw Error("DUTY_HANDOFF_READBACK_INVALID");return view;
}
export async function cancelInstantDispatch(d:InstantDispatch,c:InstantConfig,current:Current=always,send:typeof fetch=fetch){
 let receipt:InstantDispatch|null=null;try{receipt=verifyInstantDispatch(await instantJSON(c,path(d.id)+"/cancel","POST",{},current,send),d);}catch(e){requireInstantCurrent(current);if(instantSessionLost(e))throw e;}
 const view=await loadInstantClientView(c,d,current,send);
 if(view?.dispatch.state!=="CANCELLED"||view.booking||(receipt&&receipt.state!=="CANCELLED"))throw Error("DUTY_CANCEL_UNCONFIRMED");return view;
}
function verifyPresence(value:unknown):InstantPresence{
 const p=value as InstantPresence;
 if(!p||!instantUUID(p.specialist_identity_id)||!["OFFLINE","AVAILABLE_NOW","OFFERED","RESERVED","IN_CONSULTATION","COOLDOWN"].includes(p.state)||!Number.isSafeInteger(p.version)||p.version<0||(p.available_until!==undefined&&!timestamp(p.available_until))||(p.offer_id!==undefined&&!instantUUID(p.offer_id))||(p.state==="AVAILABLE_NOW"&&(!p.offer_id||!p.available_until)))throw Error("DUTY_PRESENCE_INVALID");return p;
}
export async function loadInstantSpecialistView(c:InstantConfig,current:Current=always,send:typeof fetch=fetch):Promise<InstantSpecialistView>{
 const [p,o,i]=await Promise.all([instantJSON(c,"/v1/instant/presence","GET",undefined,current,send),instantJSON(c,"/v1/specialist/offers","GET",undefined,current,send),instantJSON(c,"/v1/instant/inbox","GET",undefined,current,send)]);requireInstantCurrent(current);
 const presence=verifyPresence(p),offers=(o as {offers?:unknown})?.offers,inbox=(i as {dispatches?:unknown})?.dispatches;
 if(!Array.isArray(offers)||!offers.every(x=>x&&instantUUID(x.id)&&instantUUID(x.product_id)&&nonempty(x.topic_id)&&money(x.price_minor)&&x.currency==="RUB"&&nonempty(x.state))||new Set(offers.map(x=>x.id)).size!==offers.length||!Array.isArray(inbox)||inbox.length>20)throw Error("DUTY_SPECIALIST_VIEW_INVALID");
 const verifiedInbox=inbox.map(x=>verifyInstantSpecialistDispatch(x));if(new Set(verifiedInbox.map(x=>x.id)).size!==verifiedInbox.length)throw Error("DUTY_SPECIALIST_VIEW_INVALID");
 return {presence,offers:offers as InstantSpecialistOffer[],inbox:verifiedInbox};
}
export type InstantPresenceChange={view:InstantSpecialistView;acknowledgement:"CONFIRMED"|"CURRENT_ONLY"|"CHANGED"};
function presenceMatches(p:InstantPresence,offerID:string,available:boolean){
 return p.state===(available?"AVAILABLE_NOW":"OFFLINE")&&(!available||p.offer_id===offerID&&Date.parse(p.available_until??"")>Date.now());
}
export function instantPresenceMessage(change:InstantPresenceChange){
 if(change.acknowledgement==="CHANGED")return "Статус изменился. Показано актуальное состояние с сервера.";
 if(change.acknowledgement==="CURRENT_ONLY")return "Выполнение команды не подтверждено. Показано актуальное состояние с сервера.";
 return change.view.presence.state==="AVAILABLE_NOW"?"Дежурство включено. Время окончания подтверждено сервером.":"Дежурство выключено.";
}
export async function updateInstantPresence(offerID:string,available:boolean,expected:Pick<InstantPresence,"specialist_identity_id"|"version">,c:InstantConfig,current:Current=always,send:typeof fetch=fetch):Promise<InstantPresenceChange>{
 const expectedOwner=expected?.specialist_identity_id;
 if(!instantUUID(expectedOwner)||!Number.isSafeInteger(expected.version)||expected.version<0)throw Error("DUTY_SPECIALIST_PRIVACY_INVALID");
 if(available&&!instantUUID(offerID))throw Error("DUTY_OFFER_INVALID");
 let raw:unknown,received=false;
 try{raw=await instantJSON(c,"/v1/instant/presence","PUT",{offer_id:available?offerID:"",available},current,send);received=true;}
 catch(e){
  requireInstantCurrent(current);
  // A transport failure may happen after a committed PUT. The command has
  // no idempotency receipt, so read current state only; never retry the PUT.
  if(instantSessionLost(e)||(e instanceof InstantAPIError&&e.status<500))throw e;
 }
 const receipt=received?verifyPresence(raw):null;
 if(receipt&&receipt.specialist_identity_id!==expectedOwner)throw Error("DUTY_SPECIALIST_PRIVACY_INVALID");
 if(receipt&&receipt.version<expected.version)throw Error("DUTY_PRESENCE_READBACK_INVALID");
 const view=await loadInstantSpecialistView(c,current,send);
 if(view.presence.specialist_identity_id!==expectedOwner)throw Error("DUTY_SPECIALIST_PRIVACY_INVALID");
 if(view.presence.version<expected.version||(receipt&&view.presence.version<receipt.version))throw Error("DUTY_PRESENCE_READBACK_INVALID");
 const acknowledgement=!presenceMatches(view.presence,offerID,available)?"CHANGED":receipt&&presenceMatches(receipt,offerID,available)?"CONFIRMED":"CURRENT_ONLY";
 return {view,acknowledgement};
}
export async function answerInstantDispatch(id:string,accept:boolean,owner:string,c:InstantConfig,current:Current=always,send:typeof fetch=fetch){
 let receipt:InstantSpecialistDispatch|null=null;try{receipt=verifyInstantSpecialistDispatch(await instantJSON(c,path(id)+"/answer","POST",{accept},current,send),id);}catch(e){requireInstantCurrent(current);if(instantSessionLost(e))throw e;}
 const result=verifyInstantSpecialistDispatch(await instantJSON(c,path(id),"GET",undefined,current,send),id);
 if(result.state!==(accept?"ACCEPTED":"DECLINED")||(receipt&&receipt.state!==result.state))throw Error("DUTY_ANSWER_UNCONFIRMED");
 const view=await loadInstantSpecialistView(c,current,send);if(view.presence.specialist_identity_id!==owner)throw Error("DUTY_SPECIALIST_PRIVACY_INVALID");return view;
}
// Mutation invalidates older polls; slow reads never overlap or starve.
export function createInstantOperationScope(){
 let generation=0,working=false,reading=false;const capture=()=>{const token=++generation;return ()=>token===generation;};
 return {invalidate(){generation++;working=false;reading=false;},read(){if(working||reading)return null;reading=true;return capture();},finishRead(current:Current){if(current())reading=false;},write(){if(working)return null;working=true;reading=false;return capture();},finish(current:Current){if(current())working=false;}};
}
