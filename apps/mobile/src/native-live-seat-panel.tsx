import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {liveSeatCanCancel,liveSeatCanReserve,liveSeatLines,type LiveSeatReadback} from "../../../packages/contracts/src/live-event-seat.ts";
import {nativeLiveSeatKey,readNativeLiveSeat,liveSeatRefreshMS} from "./native-live-seat-client.ts";
export default function NativeLiveSeatPanel({baseURL,sessionCookie,eventID,canReserve}:{baseURL:string;sessionCookie?:string;eventID:string;canReserve:boolean}){
 const [page,setPage]=useState<LiveSeatReadback|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const generation=useRef(0),expires=useRef<ReturnType<typeof setTimeout>|null>(null),key=useRef("");
 const clear=useCallback(()=>{generation.current++;if(expires.current!==null){clearTimeout(expires.current);expires.current=null;}setPage(null);setBusy(false);},[]);
 const load=useCallback(async(mutation?:{kind:"RESERVE";basis:LiveSeatReadback;key:string}|{kind:"CANCEL";basis:LiveSeatReadback})=>{
  if(AppState.currentState!=="active")return;
  clear();setError("");setBusy(true);
  const epoch=generation.current,current=()=>epoch===generation.current&&AppState.currentState==="active";
  try{
   const fresh=await readNativeLiveSeat({baseURL,sessionCookie},eventID,current,mutation);
   if(!current())return;
   if(fresh.hold?.state==="ACTIVE"||mutation?.kind==="CANCEL")key.current="";
   setPage(fresh);
   if(mutation&&fresh.mutationConfirmed!==true)setError("Действие не подтверждено. Показан текущий резерв; повторная оплата недоступна.");
   expires.current=setTimeout(()=>{clear();void load();},liveSeatRefreshMS);
  }catch(cause){
   if(!current())return;
   const code=cause instanceof Error?cause.message:"";
   if(["LIVE_SEAT_SESSION_CHANGED","PERSONAL_SESSION_CHANGED","PERSONAL_SCOPE_SESSION_LOST"].includes(code))key.current="";
   setError("Состояние резерва не подтверждено. Повторите проверку, не создавая новую оплату.");
  }finally{if(current())setBusy(false);}
 },[baseURL,sessionCookie,eventID,clear]);
 useLayoutEffect(()=>{
  key.current="";clear();setError("");void load();
  const sub=AppState.addEventListener("change",state=>{clear();if(state==="active")void load();});
  return()=>{sub.remove();generation.current++;if(expires.current!==null)clearTimeout(expires.current);};
 },[load,clear]);
 return <View style={{gap:8}} accessibilityLabel="Резерв платного мероприятия">
  <Text>Резерв не является оплатой или регистрацией. Новая оплата недоступна.</Text>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load()}><Text>{busy?"Проверяем…":"Проверить мой резерв"}</Text></Pressable>
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {page&&<>
   {page.hold?liveSeatLines(page.hold).map(line=><Text key={line}>{line}</Text>):<Text>Активный резерв не найден.</Text>}
   {canReserve&&liveSeatCanReserve(page.hold)?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>{if(!key.current)key.current=nativeLiveSeatKey(eventID);void load({kind:"RESERVE",basis:page,key:key.current});}}><Text>Временно зарезервировать место (без оплаты)</Text></Pressable>:null}
   {liveSeatCanCancel(page.hold)?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load({kind:"CANCEL",basis:page})}><Text>Снять резерв</Text></Pressable>:null}
  </>}
 </View>;
}
