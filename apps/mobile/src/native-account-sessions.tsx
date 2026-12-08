import React,{useEffect,useRef,useState} from "react";
import {Alert,AppState,Pressable,Text,View} from "react-native";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";

type Session={id:string;created_at:string;expires_at:string;current:boolean};
export default function NativeAccountSessions(){
 const [sessions,setSessions]=useState<Session[]>([]);
 const [ready,setReady]=useState(false);
 const [busy,setBusy]=useState(false);
 const [notice,setNotice]=useState("");
 const generation=useRef(0);
 const lock=useRef(false);
 const request=(suffix="",mutate=false)=>fetch(canonicalAPGICOrigin+"/v1/account/devices"+suffix,{
  method:mutate?"POST":"GET",credentials:"include",cache:"no-store",
  headers:{Accept:"application/json",Origin:canonicalAPGICOrigin},
 });
 async function refresh(){
  const id=++generation.current;
  try{
   const response=await request();
   if(!response.ok)throw Error();
   const data=await response.json() as {devices:Session[]};
   if(!Array.isArray(data.devices))throw Error();
   if(id===generation.current){setSessions(data.devices);setReady(true)}
  }catch{if(id===generation.current){setSessions([]);setReady(false);setNotice("Не удалось загрузить сеансы. Повторите попытку.")}}
 }
 useEffect(()=>{
  void refresh();
  const subscription=AppState.addEventListener("change",state=>{if(state==="active")void refresh()});
  return()=>{generation.current++;subscription.remove()};
 },[]);
 function confirm(id?:string){
  if(lock.current)return;
  Alert.alert("Завершить сеансы",id?"Отозвать доступ этого устройства?":"Завершить все остальные сеансы? Текущий останется активным.",[
   {text:"Отмена",style:"cancel"},{text:"Завершить",style:"destructive",onPress:()=>void revoke(id)},
  ]);
 }
 async function revoke(id?:string){
  if(lock.current)return;
  lock.current=true;setBusy(true);setNotice("");
  try{
   const response=await request(id?"/"+encodeURIComponent(id)+"/revoke":"/revoke-others",true);
   if(!response.ok)throw Error();
   const result=await response.json() as {revoked?:boolean;revoked_count?:number};
   if(id?result.revoked!==true:typeof result.revoked_count!=="number")throw Error();
   setNotice(id?"Сеанс завершён.":"Завершено сеансов: "+result.revoked_count);
   await refresh();
  }catch{setNotice("Не удалось завершить сеанс. Обновите список.")}
  finally{lock.current=false;setBusy(false)}
 }
 return <View accessibilityLabel="Активные сеансы аккаунта" style={{gap:8,padding:8}}>
  <Text style={{fontWeight:"600"}}>Активные сеансы аккаунта</Text>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void refresh()}><Text>Обновить список сеансов</Text></Pressable>
  {ready&&sessions.map(session=><View key={session.id} style={{gap:4,paddingVertical:6}}>
   <Text>{session.current?"Текущий сеанс":"Другой сеанс"}</Text>
   <Text>Вход: {new Date(session.created_at).toLocaleString("ru-RU")}</Text>
   <Text>Действует до: {new Date(session.expires_at).toLocaleDateString("ru-RU")}</Text>
   {!session.current&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>confirm(session.id)}><Text>Отозвать доступ</Text></Pressable>}
  </View>)}
  {ready&&sessions.some(s=>s.current)&&sessions.some(s=>!s.current)&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>confirm()}><Text>Завершить все остальные сеансы</Text></Pressable>}
  <Text accessibilityLiveRegion="polite">{notice}</Text>
 </View>;
}
