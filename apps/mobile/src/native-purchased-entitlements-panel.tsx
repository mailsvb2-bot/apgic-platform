import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Linking,Pressable,Text,View} from "react-native";
import {subscriptionNoticeLabel} from "../../../packages/contracts/src/store-subscription-history.ts";
import {livePurchaseLines} from "../../../packages/contracts/src/live-event-purchase-history.ts";
import {freeLiveRegistrationLines,freeLiveMayRequestEntry} from "../../../packages/contracts/src/free-live-registration-history.ts";
import {openNativeLiveCalendar} from "./native-live-calendar.ts";
import {liveCalendarAvailable} from "../../../packages/contracts/src/booking-calendar-export.ts";
import {openNativeFreeEvent} from "./native-live-registration-client.ts";
import {formatFinanceMinor} from "../../../packages/contracts/src/finance-money.ts";
import {nativeEntitlementFreshMS,readNativeEntitlementHistory,type NativeEntitlementHistory,type NativeEntitlementKind} from "./native-purchased-entitlements.ts";
const labels:Record<string,string>={INITIAL_PURCHASE:"Покупка подтверждена",ACTIVE:"Действует",GRACE:"Льготный период",HOLD:"Приостановлена",EXPIRED:"Срок истёк",REVOKED:"Право отозвано",REVIEW_REQUIRED:"Требуется проверка",RESTRICTED:"Действуют ограничения аккаунта",UNVERIFIED:"Не подтверждено"};
export default function NativePurchasedEntitlementsPanel({kind,baseURL,sessionCookie,identity,onSessionLost}:{kind:NativeEntitlementKind;baseURL:string;sessionCookie?:string;identity:string;onSessionLost:()=>void}){
 const [result,setResult]=useState<NativeEntitlementHistory|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const generation=useRef(0),expires=useRef<ReturnType<typeof setTimeout>|null>(null),path=useRef<string[]>([""]),opened=useRef(false),inFlight=useRef(false);
 const clear=useCallback(()=>{generation.current++;if(expires.current!==null){clearTimeout(expires.current);expires.current=null;}inFlight.current=false;setResult(null);setBusy(false);},[]);
 const load=useCallback(async(open?:{entitlement:string;target:string}|{eventID:string;registrationID:string}|{calendarEventID:string;paid:boolean;registrationID?:string}):Promise<void>=>{
  if(AppState.currentState!=="active")return;
  clear();setError("");setBusy(true);inFlight.current=true;
  const epoch=generation.current,current=()=>epoch===generation.current&&AppState.currentState==="active";
  try{
   const fresh=await readNativeEntitlementHistory({baseURL,sessionCookie},identity,kind,path.current.at(-1)??"",current);
   if(!current())return;
   if(open){
    if("calendarEventID" in open){
     const valid=fresh.kind==="free-live-event-registrations"&&!open.paid&&fresh.page.items.some(item=>item.event_id===open.calendarEventID&&item.id===open.registrationID&&liveCalendarAvailable(item.event_state,item.registration_state,true,item.ends_at))||fresh.kind==="live-event-purchases"&&open.paid&&fresh.page.items.some(item=>item.event_id===open.calendarEventID&&liveCalendarAvailable(item.event_state,item.registration_state,item.payment_verified));
     if(!valid)throw new Error("LIVE_EVENT_CALENDAR_UNAVAILABLE");
     await openNativeLiveCalendar({baseURL,sessionCookie},open.calendarEventID,identity,open.paid,open.registrationID,current,uri=>Linking.openURL(uri));return;
    }
    if("eventID" in open){
     if(fresh.kind!=="free-live-event-registrations"||!fresh.page.items.some(item=>item.event_id===open.eventID&&item.id===open.registrationID&&freeLiveMayRequestEntry(item)))throw new Error("LIVE_FREE_ENTRY_UNAVAILABLE");
     await openNativeFreeEvent({baseURL,sessionCookie},open.eventID,open.registrationID,identity,current,uri=>Linking.openURL(uri));return;
    }
    if(fresh.kind!=="subscriptions"||!fresh.page.items.some(item=>item.entitlement_id===open.entitlement&&item.management.action==="MANAGE_EXTERNALLY"&&item.management.management_target===open.target))throw new Error("ENTITLEMENT_MANAGEMENT_CHANGED");
    await Linking.openURL(open.target);return;
   }
   setResult(fresh);expires.current=setTimeout(()=>{clear();if(opened.current&&AppState.currentState==="active")void load();},nativeEntitlementFreshMS(fresh));
  }catch(cause){
   if(!current())return;
   const code=cause instanceof Error?cause.message:"";
   if(["PERSONAL_SCOPE_SESSION_LOST","ENTITLEMENT_SESSION_CHANGED","PERSONAL_SESSION_CHANGED","LIVE_PURCHASE_SESSION_CHANGED","LIVE_FREE_HISTORY_SESSION_CHANGED","LIVE_REGISTRATION_SESSION_CHANGED"].includes(code)){opened.current=false;clear();onSessionLost();return;}
   setError("Не удалось подтвердить сведения на сервере. Обновите список.");
  }finally{if(current()){inFlight.current=false;setBusy(false);}}
 },[baseURL,sessionCookie,identity,kind,onSessionLost,clear]);
 useLayoutEffect(()=>{
  opened.current=false;path.current=[""];clear();setError("");
  const sub=AppState.addEventListener("change",state=>{clear();setError("");if(state==="active"&&opened.current)void load();});
  const retry=setInterval(()=>{if(opened.current&&AppState.currentState==="active"&&!inFlight.current&&expires.current===null)void load();},5000);
  return()=>{sub.remove();clearInterval(retry);generation.current++;if(expires.current!==null)clearTimeout(expires.current);};
 },[load,clear]);
 const title=kind==="subscriptions"?"Подписки в магазинах приложений":kind==="ai-packages"?"Пакеты ИИ-сессий":kind==="free-live-event-registrations"?"Мои бесплатные мероприятия":"Мои платные мероприятия";
 return <View style={{gap:8}} accessibilityLabel={title}>
  <Text style={{fontWeight:"700"}}>{title}</Text>
  <Text>{kind==="subscriptions"?"Продление и отмена выполняются в исходном магазине; сроки списаний не подтверждены.":kind==="ai-packages"?"Только подтверждённые пакеты, не денежный баланс. Покупка здесь пока недоступна.":kind==="free-live-event-registrations"?"Ваши регистрации и уведомления, включая отменённые и завершённые мероприятия. Вход подтверждает сервер.":"История резервов, оплаты и возвратов. Платный вход пока не настроен."}</Text>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{opened.current=true;path.current=[""];void load();}}><Text>{busy?"Проверяем…":"Проверить "+(kind==="subscriptions"?"подписки":kind==="ai-packages"?"пакеты":"мероприятия")}</Text></Pressable>
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {result&&<View style={{gap:8}}>
   <Text>Проверено: {new Date(result.page.observed_at).toLocaleString("ru-RU")}</Text>
   {result.page.items.length===0?<Text>Подтверждённых записей на этой странице нет.</Text>:null}
   {result.kind==="subscriptions"?result.page.items.map(item=><View key={item.entitlement_id} style={{gap:4}}>
    <Text>{item.product_ref}: {labels[item.access_state]}. Право {item.access_allowed?"действует":"не действует"}. Срок окончания неизвестен.</Text>
    {subscriptionNoticeLabel(item)&&<Text accessibilityRole="summary">{subscriptionNoticeLabel(item)}</Text>}
    {item.management.action==="MANAGE_EXTERNALLY"?<Pressable accessibilityRole="link" disabled={busy} onPress={()=>void load({entitlement:item.entitlement_id,target:item.management.management_target})}><Text>Управлять в исходном магазине</Text></Pressable>:<Text>Путь управления не подтверждён.</Text>}
   </View>):result.kind==="live-event-purchases"?result.page.items.map(item=><View key={item.id} style={{gap:4}}><Text>{item.title} · {new Date(item.starts_at).toLocaleString("ru-RU")}</Text>{livePurchaseLines(item).map(line=><Text key={line}>{line}</Text>)}{liveCalendarAvailable(item.event_state,item.registration_state,item.payment_verified)&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load({calendarEventID:item.event_id,paid:true})}><Text>Экспорт .ics в браузере (может потребоваться вход)</Text></Pressable>}</View>):result.kind==="free-live-event-registrations"?result.page.items.map(item=><View key={item.id} style={{gap:4}}><Text>{item.title} · {new Date(item.starts_at).toLocaleString("ru-RU")}</Text>{freeLiveRegistrationLines(item).map((line,i)=><Text key={line+i}>{line}</Text>)}
    {liveCalendarAvailable(item.event_state,item.registration_state,true,item.ends_at)&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load({calendarEventID:item.event_id,paid:false,registrationID:item.id})}><Text>Экспорт .ics в браузере (может потребоваться вход)</Text></Pressable>}
    {freeLiveMayRequestEntry(item)&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load({eventID:item.event_id,registrationID:item.id})}><Text>Получить защищённый вход в эфир</Text></Pressable>}
   </View>):result.page.items.map(item=><View key={item.entitlement_id} style={{gap:4}}>
    <Text>{labels[item.state]}. Действует до {new Date(item.valid_until).toLocaleString("ru-RU")}.</Text>
    <Text>Исходный заказ: {formatFinanceMinor(item.amount_minor,item.currency)} · {item.store_method==="APPLE_IAP"?"App Store":"Google Play"}. Не текущая цена и не сумма возврата.</Text>
    <Text>Приобретено {item.purchased_units}; использовано {item.consumed_units}; в резерве {item.reserved_units}; доступно {item.available_units} сессий.</Text>
   </View>)}
   <Pressable accessibilityRole="button" disabled={busy||path.current.length<2} onPress={()=>{path.current.pop();void load();}}><Text>Предыдущая страница</Text></Pressable>
   <Pressable accessibilityRole="button" disabled={busy||!result.page.next_cursor} onPress={()=>{if(result.page.next_cursor){path.current.push(result.page.next_cursor);void load();}}}><Text>Следующая страница</Text></Pressable>
  </View>}
 </View>;
}
