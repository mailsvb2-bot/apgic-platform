import React,{useEffect,useLayoutEffect,useRef,useState} from "react";
import {AppState,Linking,Pressable,Text,View} from "react-native";
import {formatFinanceMinor} from "../../../packages/contracts/src/finance-money.ts";
import {nativeEntitlementFreshMS,readNativeEntitlementHistory,type NativeEntitlementHistory,type NativeEntitlementKind} from "./native-purchased-entitlements.ts";
const labels:Record<string,string>={INITIAL_PURCHASE:"Покупка подтверждена",ACTIVE:"Действует",GRACE:"Льготный период",HOLD:"Приостановлена",EXPIRED:"Срок истёк",REVOKED:"Право отозвано",REVIEW_REQUIRED:"Требуется проверка",RESTRICTED:"Действуют ограничения аккаунта",UNVERIFIED:"Не подтверждено"};
export default function NativePurchasedEntitlementsPanel({kind,baseURL,sessionCookie,identity,onSessionLost}:{kind:NativeEntitlementKind;baseURL:string;sessionCookie?:string;identity:string;onSessionLost:()=>void}){
 const [result,setResult]=useState<NativeEntitlementHistory|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const generation=useRef(0),expires=useRef<ReturnType<typeof setTimeout>|null>(null),path=useRef<string[]>([""]);
 const clear=()=>{generation.current++;if(expires.current!==null){clearTimeout(expires.current);expires.current=null;}setResult(null);setBusy(false);};
 useLayoutEffect(()=>{path.current=[""];clear();setError("");return()=>{generation.current++;if(expires.current!==null)clearTimeout(expires.current);};},[kind,baseURL,sessionCookie,identity]);
 useEffect(()=>{const sub=AppState.addEventListener("change",state=>{if(state!=="active"){clear();setError("");}});return()=>sub.remove();},[]);
 async function load(open?:{entitlement:string;target:string}){
  if(AppState.currentState!=="active")return;
  clear();setError("");setBusy(true);
  const epoch=generation.current,current=()=>epoch===generation.current&&AppState.currentState==="active";
  try{
   const fresh=await readNativeEntitlementHistory({baseURL,sessionCookie},identity,kind,path.current.at(-1)??"",current);
   if(!current())return;
   if(open){
    if(fresh.kind!=="subscriptions"||!fresh.page.items.some(item=>item.entitlement_id===open.entitlement&&item.management.action==="MANAGE_EXTERNALLY"&&item.management.management_target===open.target))throw new Error("ENTITLEMENT_MANAGEMENT_CHANGED");
    await Linking.openURL(open.target);return;
   }
   setResult(fresh);expires.current=setTimeout(()=>{clear();setError("Сведения устарели. Обновите список.");},nativeEntitlementFreshMS(fresh));
  }catch(cause){
   if(!current())return;
   const code=cause instanceof Error?cause.message:"";
   if(["PERSONAL_SCOPE_SESSION_LOST","ENTITLEMENT_SESSION_CHANGED","PERSONAL_SESSION_CHANGED"].includes(code)){clear();onSessionLost();return;}
   setError("Не удалось подтвердить сведения на сервере. Обновите список.");
  }finally{if(current())setBusy(false);}
 }
 const title=kind==="subscriptions"?"Подписки в магазинах приложений":"Пакеты ИИ-сессий";
 return <View style={{gap:8}} accessibilityLabel={title}>
  <Text style={{fontWeight:"700"}}>{title}</Text>
  <Text>{kind==="subscriptions"?"Продление и отмена выполняются в исходном магазине; сроки списаний не подтверждены.":"Только подтверждённые пакеты, не денежный баланс. Покупка здесь пока недоступна."}</Text>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{path.current=[""];void load();}}><Text>{busy?"Проверяем…":"Проверить "+(kind==="subscriptions"?"подписки":"пакеты")}</Text></Pressable>
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {result&&<View style={{gap:8}}>
   <Text>Проверено: {new Date(result.page.observed_at).toLocaleString("ru-RU")}</Text>
   {result.page.items.length===0?<Text>Подтверждённых записей на этой странице нет.</Text>:null}
   {result.kind==="subscriptions"?result.page.items.map(item=><View key={item.entitlement_id} style={{gap:4}}>
    <Text>{item.product_ref}: {labels[item.access_state]}. Право {item.access_allowed?"действует":"не действует"}. Срок окончания неизвестен.</Text>
    {item.management.action==="MANAGE_EXTERNALLY"?<Pressable accessibilityRole="link" disabled={busy} onPress={()=>void load({entitlement:item.entitlement_id,target:item.management.management_target})}><Text>Управлять в исходном магазине</Text></Pressable>:<Text>Путь управления не подтверждён.</Text>}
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
