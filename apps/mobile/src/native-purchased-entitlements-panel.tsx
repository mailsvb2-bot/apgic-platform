import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Linking,Pressable,Text,View} from "react-native";
import type {StoreSubscriptionObservationPage,FreeLiveRegistrationItem} from "../../../packages/contracts/src/generated/apgic-v1";
import {subscriptionStateLabels,subscriptionNoticeLabel,subscriptionRecoveryLabel,subscriptionObservationLabel,requireSubscriptionManagementTarget} from "../../../packages/contracts/src/store-subscription-history.ts";
import {livePurchaseDetailLines,type LivePurchaseDetail,livePurchaseLines} from "../../../packages/contracts/src/live-event-purchase-history.ts";
import {freeLiveRegistrationLines,freeLiveMayRequestEntry,freeLiveMayCancel,freeLiveMayReregister} from "../../../packages/contracts/src/free-live-registration-history.ts";
import {openNativeLiveCalendar} from "./native-live-calendar.ts";
import {liveCalendarAvailable} from "../../../packages/contracts/src/booking-calendar-export.ts";
import {openNativeFreeEvent} from "./native-live-registration-client.ts";
import {formatFinanceMinor} from "../../../packages/contracts/src/finance-money.ts";
import {nativeEntitlementFreshMS,readNativeEntitlementView,cancelNativeFreeRegistrationFromHistory,reregisterNativeFreeRegistrationFromHistory,type NativeEntitlementHistory,type NativeEntitlementKind} from "./native-purchased-entitlements.ts";
const labels:Record<string,string>={INITIAL_PURCHASE:"Покупка подтверждена",ACTIVE:"Действует",GRACE:"Льготный период",HOLD:"Приостановлена",EXPIRED:"Срок истёк",REVOKED:"Право отозвано",REVIEW_REQUIRED:"Требуется проверка",RESTRICTED:"Действуют ограничения аккаунта",UNVERIFIED:"Не подтверждено"};
export default function NativePurchasedEntitlementsPanel({kind,baseURL,sessionCookie,identity,onSessionLost}:{kind:NativeEntitlementKind;baseURL:string;sessionCookie?:string;identity:string;onSessionLost:()=>void}){
 const [result,setResult]=useState<NativeEntitlementHistory|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const [detail,setDetail]=useState<LivePurchaseDetail|null>(null),detailHold=useRef("");
 const [subscriptionPage,setSubscriptionPage]=useState<StoreSubscriptionObservationPage|null>(null),subscriptionID=useRef(""),subscriptionPath=useRef<string[]>([""]);
 const generation=useRef(0),expires=useRef<ReturnType<typeof setTimeout>|null>(null),path=useRef<string[]>([""]),opened=useRef(false),inFlight=useRef(false);
 const clear=useCallback(()=>{generation.current++;if(expires.current!==null){clearTimeout(expires.current);expires.current=null;}inFlight.current=false;setResult(null);setDetail(null);setSubscriptionPage(null);setBusy(false);},[]);
 const load=useCallback(async(open?:{subscriptionID:string}|{purchaseHoldID:string}|{entitlement:string;target:string}|{eventID:string;registrationID:string}|{calendarEventID:string;paid:boolean;registrationID?:string}|{cancelRegistration:FreeLiveRegistrationItem}|{reregisterRegistration:FreeLiveRegistrationItem}):Promise<void>=>{
  if(AppState.currentState!=="active")return;
  clear();setError("");setBusy(true);inFlight.current=true;
  const epoch=generation.current,current=()=>epoch===generation.current&&AppState.currentState==="active";
  try{
   const cursor=path.current.at(-1)??"";
   if(open&&"subscriptionID" in open){subscriptionID.current=open.subscriptionID;subscriptionPath.current=[""];}
   if(open&&"purchaseHoldID" in open)detailHold.current=open.purchaseHoldID;
   const selection=kind==="subscriptions"&&subscriptionID.current&&(!open||"subscriptionID" in open)
    ? {entitlementID:subscriptionID.current,after:subscriptionPath.current.at(-1)??""}
    :kind==="live-event-purchases"&&detailHold.current&&(!open||"purchaseHoldID" in open)?{purchaseHoldID:detailHold.current}:null;
   const fresh=open&&"cancelRegistration" in open
    ? await cancelNativeFreeRegistrationFromHistory({baseURL,sessionCookie},identity,cursor,open.cancelRegistration,current)
    : open&&"reregisterRegistration" in open
     ? await reregisterNativeFreeRegistrationFromHistory({baseURL,sessionCookie},identity,cursor,open.reregisterRegistration,current)
     : await readNativeEntitlementView({baseURL,sessionCookie},identity,kind,cursor,selection,current);
   if(!current())return;
   if(fresh.kind==="subscription-observations"||fresh.kind==="live-event-purchase-detail"){
    if(fresh.kind==="subscription-observations")setSubscriptionPage(fresh.page);else setDetail(fresh.detail);
    expires.current=setTimeout(()=>{clear();if(opened.current&&AppState.currentState==="active")void load();},nativeEntitlementFreshMS(fresh));
    return;
   }
   if(open&&!("purchaseHoldID" in open)&&!("subscriptionID" in open)&&!("cancelRegistration" in open)&&!("reregisterRegistration" in open)){
    if("calendarEventID" in open){
     const valid=fresh.kind==="free-live-event-registrations"&&!open.paid&&fresh.page.items.some(item=>item.event_id===open.calendarEventID&&item.id===open.registrationID&&liveCalendarAvailable(item.event_state,item.registration_state,true,item.ends_at))||fresh.kind==="live-event-purchases"&&open.paid&&fresh.page.items.some(item=>item.event_id===open.calendarEventID&&liveCalendarAvailable(item.event_state,item.registration_state,item.payment_verified));
     if(!valid)throw new Error("LIVE_EVENT_CALENDAR_UNAVAILABLE");
     await openNativeLiveCalendar({baseURL,sessionCookie},open.calendarEventID,identity,open.paid,open.registrationID,current,uri=>Linking.openURL(uri));return;
    }
    if("eventID" in open){
     if(fresh.kind!=="free-live-event-registrations"||!fresh.page.items.some(item=>item.event_id===open.eventID&&item.id===open.registrationID&&freeLiveMayRequestEntry(item)))throw new Error("LIVE_FREE_ENTRY_UNAVAILABLE");
     await openNativeFreeEvent({baseURL,sessionCookie},open.eventID,open.registrationID,identity,current,uri=>Linking.openURL(uri));return;
    }
    if(fresh.kind!=="subscriptions")throw new Error("ENTITLEMENT_MANAGEMENT_CHANGED");
    const target=requireSubscriptionManagementTarget(fresh.page,open.entitlement,open.target);
    if(!current())return;
    await Linking.openURL(target);return;
   }
   setResult(fresh);expires.current=setTimeout(()=>{clear();if(opened.current&&AppState.currentState==="active")void load();},nativeEntitlementFreshMS(fresh));
  }catch(cause){
   if(!current())return;
   const code=cause instanceof Error?cause.message:"";
   if(["PERSONAL_SCOPE_SESSION_LOST","ENTITLEMENT_SESSION_CHANGED","PERSONAL_SESSION_CHANGED","LIVE_PURCHASE_SESSION_CHANGED","LIVE_FREE_HISTORY_SESSION_CHANGED","LIVE_REGISTRATION_SESSION_CHANGED","SUBSCRIPTION_SESSION_CHANGED"].includes(code)){opened.current=false;clear();onSessionLost();return;}
   setError(kind==="live-event-purchases"&&detailHold.current?"Не удалось подтвердить исходный резерв. Повторите проверку.":"Не удалось подтвердить сведения на сервере. Обновите список.");
  }finally{if(current()){inFlight.current=false;setBusy(false);}}
 },[baseURL,sessionCookie,identity,kind,onSessionLost,clear]);
 useLayoutEffect(()=>{
  opened.current=false;detailHold.current="";subscriptionID.current="";subscriptionPath.current=[""];path.current=[""];clear();setError("");
  const sub=AppState.addEventListener("change",state=>{clear();setError("");if(state==="active"&&opened.current)void load();});
  const retry=setInterval(()=>{if(opened.current&&AppState.currentState==="active"&&!inFlight.current&&expires.current===null)void load();},5000);
  return()=>{sub.remove();clearInterval(retry);generation.current++;if(expires.current!==null)clearTimeout(expires.current);};
 },[load,clear]);
 const title=kind==="subscriptions"?"Подписки в магазинах приложений":kind==="ai-packages"?"Пакеты ИИ-сессий":kind==="free-live-event-registrations"?"Мои бесплатные мероприятия":"Мои платные мероприятия";
 return <View style={{gap:8}} accessibilityLabel={title}>
  <Text style={{fontWeight:"700"}}>{title}</Text>
  <Text>{kind==="subscriptions"?"Продление и отмена выполняются в исходном магазине; сроки списаний не подтверждены.":kind==="ai-packages"?"Только подтверждённые пакеты, не денежный баланс. Покупка здесь пока недоступна.":kind==="free-live-event-registrations"?"Ваши регистрации и уведомления, включая отменённые и завершённые мероприятия. Вход подтверждает сервер.":"История резервов, оплаты и возвратов. Платный вход пока не настроен."}</Text>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{opened.current=true;detailHold.current="";subscriptionID.current="";subscriptionPath.current=[""];path.current=[""];void load();}}><Text>{busy?"Проверяем…":"Проверить "+(kind==="subscriptions"?"подписки":kind==="ai-packages"?"пакеты":"мероприятия")}</Text></Pressable>
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {error&&kind==="live-event-purchases"&&detailHold.current&&<View>
   <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load()}><Text>Повторить проверку исходного резерва</Text></Pressable>
   <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{detailHold.current="";void load();}}><Text>Вернуться к списку</Text></Pressable>
  </View>}
  {detail&&<View accessibilityLabel="Исходный резерв мероприятия"><Text accessibilityRole="header">{detail.item.title}</Text>{livePurchaseDetailLines(detail).map((line,i)=><Text key={i}>{line}</Text>)}<Pressable accessibilityRole="button" onPress={()=>{detailHold.current="";void load();}}><Text>Вернуться к списку</Text></Pressable></View>}
  {subscriptionPage&&<View accessibilityLabel="Полная история подписки"><Text accessibilityRole="header">Полная история подписки</Text><Text>Идентификатор подписки для поддержки: {subscriptionPage.entitlement_id}</Text><Text>Текущее состояние: {subscriptionStateLabels[subscriptionPage.access_state]}.</Text><Text>Это изменения доступа, не подтверждение списания или продления.</Text>{subscriptionPage.items.length?subscriptionPage.items.map(row=><Text key={row.event_id}>{subscriptionObservationLabel(row)}</Text>):<Text>Нет подписанных наблюдений на этой странице.</Text>}
   <Pressable accessibilityRole="button" disabled={busy||subscriptionPath.current.length<2} onPress={()=>{subscriptionPath.current.pop();void load();}}><Text>Предыдущая страница истории</Text></Pressable>
   <Pressable accessibilityRole="button" disabled={busy||!subscriptionPage.next_cursor} onPress={()=>{if(subscriptionPage.next_cursor){subscriptionPath.current.push(subscriptionPage.next_cursor);void load();}}}><Text>Следующая страница истории</Text></Pressable>
   <Pressable accessibilityRole="button" onPress={()=>{subscriptionID.current="";subscriptionPath.current=[""];void load();}}><Text>Вернуться к подпискам</Text></Pressable>
  </View>}
  {result&&!detail&&!subscriptionPage&&<View style={{gap:8}}>
   <Text>Проверено: {new Date(result.page.observed_at).toLocaleString("ru-RU")}</Text>
   {result.page.items.length===0?<Text>Подтверждённых записей на этой странице нет.</Text>:null}
   {result.kind==="subscriptions"?result.page.items.map(item=><View key={item.entitlement_id} style={{gap:4}}>
    <Text>{item.product_ref}: {labels[item.access_state]}. Право {item.access_allowed?"действует":"не действует"}. Срок окончания неизвестен.</Text>
    {subscriptionNoticeLabel(item)&&<Text accessibilityRole="summary">{subscriptionNoticeLabel(item)}</Text>}
    {subscriptionRecoveryLabel(item)&&<Text>{subscriptionRecoveryLabel(item)}</Text>}
    {item.observation_history?<View accessibilityLabel="История подтверждённых наблюдений подписки"><Text accessibilityRole="header">История подтверждённых наблюдений</Text><Text>Это изменения доступа, не подтверждение списания, продления или возврата.</Text>{item.observation_history.items.length===0?<Text>Подтверждённых наблюдений магазина пока нет.</Text>:item.observation_history.items.map(event=><Text key={event.event_id}>{subscriptionObservationLabel(event)}</Text>)}{item.observation_history.truncated?<Text>Показаны последние 10 наблюдений. Более ранние доступны в полной истории.</Text>:null}<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load({subscriptionID:item.entitlement_id})}><Text>Открыть полную историю подписки</Text></Pressable></View>:null}
    {item.management.action==="MANAGE_EXTERNALLY"?<Pressable accessibilityRole="link" disabled={busy} onPress={()=>void load({entitlement:item.entitlement_id,target:item.management.management_target})}><Text>Управлять в исходном магазине</Text></Pressable>:<Text>Путь управления не подтверждён.</Text>}
   </View>):result.kind==="live-event-purchases"?result.page.items.map(item=><View key={item.id} style={{gap:4}}><Text>{item.title} · {new Date(item.starts_at).toLocaleString("ru-RU")}</Text>{livePurchaseLines(item).map((line,i)=><Text key={i}>{line}</Text>)}<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load({purchaseHoldID:item.id})}><Text>Открыть исходный резерв</Text></Pressable>{liveCalendarAvailable(item.event_state,item.registration_state,item.payment_verified)&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load({calendarEventID:item.event_id,paid:true})}><Text>Экспорт .ics в браузере (может потребоваться вход)</Text></Pressable>}</View>):result.kind==="free-live-event-registrations"?result.page.items.map(item=><View key={item.id} style={{gap:4}}><Text>{item.title} · {new Date(item.starts_at).toLocaleString("ru-RU")}</Text>{freeLiveRegistrationLines(item).map((line,i)=><Text key={line+i}>{line}</Text>)}
    {liveCalendarAvailable(item.event_state,item.registration_state,true,item.ends_at)&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load({calendarEventID:item.event_id,paid:false,registrationID:item.id})}><Text>Экспорт .ics в браузере (может потребоваться вход)</Text></Pressable>}
    {freeLiveMayCancel(item)&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load({cancelRegistration:item})}><Text>Отменить регистрацию</Text></Pressable>}
    {freeLiveMayReregister(item)&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load({reregisterRegistration:item})}><Text>Зарегистрироваться повторно бесплатно</Text></Pressable>}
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
