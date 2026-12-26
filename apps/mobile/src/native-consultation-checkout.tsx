import React,{useEffect,useLayoutEffect,useRef,useState} from "react";
import {AppState,Linking,Pressable,Text,View} from "react-native";
import NativeReservationWithdrawal from "./native-reservation-withdrawal.tsx";
import {readOwnedOrderForBooking} from "./mobile-booking-client.ts";
import {createConsultationViewAuthority} from "../../../packages/contracts/src/consultation-access.ts";
import {isResumableConsultationOrder,matchesConsultationResumeOption,matchesConsultationCheckoutResult} from "../../../packages/contracts/src/consultation-checkout-resume.ts";
import type {OrderStatus} from "../../../packages/contracts/src/generated/apgic-v1.ts";
import {validHold,type Hold} from "../../../packages/contracts/src/client-waitlist.ts";

type Option={resume_created?:boolean;resume_order_id?:string;method_code:string;amount_minor:number;currency:string;execution_owner:string;apgic_accepts_funds:boolean};
export default function NativeConsultationCheckout({baseURL,hold,sessionCookie,onChanged,onConfirmed,onSessionLost}:{baseURL:string;hold:Hold;sessionCookie?:string;onChanged?:()=>void;onConfirmed?:()=>void;onSessionLost?:()=>void}){
 const [option,setOption]=useState<Option|null>(null);
 const [message,setMessage]=useState("");
 const [busy,setBusy]=useState(false);
 const [confirmed,setConfirmed]=useState(false);
 const lock=useRef(false);
 const authority=useRef(createConsultationViewAuthority()).current;
 useLayoutEffect(()=>{authority.invalidate();lock.current=false;setBusy(false);setOption(null);setConfirmed(false);setMessage("");return()=>authority.invalidate();},[authority,baseURL,hold.id,hold.booking_id,sessionCookie]);
 async function request(path:string,body?:unknown){
  const res=await fetch(new URL(path,baseURL).toString(),{method:body===undefined?"GET":"POST",cache:"no-store",credentials:"include",headers:{"Content-Type":"application/json",...(sessionCookie?{Cookie:sessionCookie}:{})},...(body===undefined?{}:{body:JSON.stringify(body)})});
  if(res.status===401||res.status===403)throw new Error("BOOKING_SESSION_REQUIRED");
  if(!res.ok)throw new Error("Оплата или проверка статуса пока недоступна.");
  return res.json();
 }
 async function refresh(){
  if(lock.current||AppState.currentState!=="active")return;
  lock.current=true;setBusy(true);setOption(null);setConfirmed(false);
  const current=authority.capture();
  try{
   const fresh=await request("/v1/slot-holds/"+encodeURIComponent(hold.id));
   if(!current())return;
   if(fresh?.id===hold.id&&fresh?.booking_id===hold.booking_id&&["CANCELLED","EXPIRED"].includes(fresh.booking_state)){setMessage(fresh.booking_state==="CANCELLED"?"Резерв снят.":"Срок резерва истёк.");return;}
   if(!validHold(fresh)||fresh.id!==hold.id||fresh.booking_id!==hold.booking_id)throw new Error("Резерв не подтверждён.");
   let status:OrderStatus|null=null;
   if(fresh.booking_state!=="HELD"){
    status=await readOwnedOrderForBooking({baseURL,sessionCookie},hold.booking_id);
    if(!current())return;
    setConfirmed(status.payment_state==="CAPTURED"&&status.booking_state==="CONFIRMED"&&!status.refund_state);
    setMessage(status.refund_state?"Возврат: "+status.refund_state:status.payment_state==="CAPTURED"&&status.booking_state==="CONFIRMED"?"Оплата и запись подтверждены.":"Состояние записи: "+status.booking_state+". Оплата проверяется.");
    if(!isResumableConsultationOrder(fresh,status))return;
   }
   if(Date.parse(fresh.expires_at)>Date.now()){
    try{
     const data=await request("/v1/slot-holds/"+encodeURIComponent(hold.id)+"/checkout-options");
     const selected=data?.hold_id===hold.id&&Array.isArray(data.options)?data.options.find((o:Option)=>(fresh.booking_state==="HELD"?o.resume_created!==true:matchesConsultationResumeOption(fresh,status,o))&&o.method_code==="BANK_CARD"&&o.currency==="RUB"&&Number.isSafeInteger(o.amount_minor)&&o.amount_minor>0&&o.execution_owner==="EXTERNAL_PROVIDER"&&o.apgic_accepts_funds===false):null;
     if(current()){setOption(selected??null);setMessage(selected?"":status?"Состояние записи: "+status.booking_state+". Повторная оплата недоступна.":"Нет доступного банковского способа оплаты.");}
    }catch(cause){
     if(cause instanceof Error&&cause.message==="BOOKING_SESSION_REQUIRED")throw cause;
     if(current())setMessage(status?"Состояние записи: "+status.booking_state+". Банковская форма недоступна.":"Нет доступного банковского способа оплаты.");
    }
   }
  }catch(e){if(current()){if(e instanceof Error&&["BOOKING_SESSION_REQUIRED","ORDER_SESSION_REQUIRED"].includes(e.message)){onSessionLost?.();setMessage("Войдите в аккаунт APGIC.");}else setMessage("Не удалось проверить оплату.");}}
  finally{if(current()){lock.current=false;setBusy(false);}}
 }
 useEffect(()=>{void refresh();const sub=AppState.addEventListener("change",state=>{if(state==="active")void refresh();else{authority.invalidate();lock.current=false;setBusy(false);setOption(null);setConfirmed(false);}});return()=>sub.remove();},[baseURL,hold.id,hold.booking_id,sessionCookie]);
 async function pay(){
  if(!option||lock.current||AppState.currentState!=="active")return;
  lock.current=true;setBusy(true);setOption(null);setConfirmed(false);
  const current=authority.capture();
  try{
   const result=await request("/v1/checkout-instructions",{hold_id:hold.id,method_code:option.method_code,amount_minor:option.amount_minor,currency:option.currency,...(option.resume_order_id?{expected_order_id:option.resume_order_id}:{})});
   if(!current())return;
   if(!matchesConsultationCheckoutResult(hold,option,result)||typeof result.payment_url!=="string")throw new Error("Банковская форма не подтверждена.");
   const bank=new URL(result.payment_url);
   if(bank.protocol!=="https:"||bank.username||bank.password||bank.port||bank.hash||!["tbank.ru","tinkoff.ru"].some(domain=>bank.hostname===domain||bank.hostname.endsWith("."+domain)))throw new Error("Недопустимый адрес банка.");
   if(current()){setMessage("Ожидаем подтверждения банка. Вернитесь в приложение после оплаты.");await Linking.openURL(bank.href);if(current())onChanged?.();}
  }catch(e){if(current()){if(e instanceof Error&&["BOOKING_SESSION_REQUIRED","ORDER_SESSION_REQUIRED"].includes(e.message)){onSessionLost?.();setMessage("Войдите в аккаунт APGIC.");}else setMessage(e instanceof Error?e.message:"Оплата не начата.");}}
  finally{if(current()){lock.current=false;setBusy(false);}}
 }
 return <View style={{gap:8}}>
  <NativeReservationWithdrawal holdID={hold.id} baseURL={baseURL} sessionCookie={sessionCookie} disabled={busy} onChanged={()=>{setOption(null);setConfirmed(false);void refresh();onChanged?.();}}/>
  {option?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void pay()}><Text>{option.resume_created?"Продолжить оплату":"Оплатить картой"} · {(option.amount_minor/100).toLocaleString("ru-RU")} ₽</Text></Pressable>:null}
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void refresh()}><Text>{busy?"Проверяем…":"Проверить оплату и запись"}</Text></Pressable>
  {confirmed&&onConfirmed?<Pressable accessibilityRole="button" disabled={busy} onPress={onConfirmed}><Text>Открыть подтверждённую запись</Text></Pressable>:null}
  {message?<Text accessibilityRole="alert">{message}</Text>:null}
 </View>;
}
