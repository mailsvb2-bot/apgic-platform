import React,{useEffect,useRef,useState} from "react";
import {Pressable,Text,View} from "react-native";
import {validEntries,type Entry} from "../../../packages/contracts/src/client-waitlist.ts";
import type {ClientPersonalBooking} from "../../../packages/contracts/src/client-personal.ts";

export default function ClientWaitlistPanel({baseURL,bookings,onSessionLost,onChanged}:{baseURL:string;bookings:ClientPersonalBooking[];onSessionLost:()=>void;onChanged:()=>void}){
  const [entries,setEntries]=useState<Entry[]|null>(null);
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState("");
  const active=useRef(false);
  const locked=useRef(false);
  useEffect(()=>{active.current=true;return()=>{active.current=false;};},[]);
  async function request(path:string,method="GET",body?:unknown){
    const res=await fetch(new URL(path,baseURL).toString(),{method,credentials:"include",cache:"no-store",headers:{"Content-Type":"application/json"},...(body===undefined?{}:{body:JSON.stringify(body)})});
    if(res.status===401||res.status===403){if(active.current){setEntries(null);onSessionLost();}throw new Error("Сессия недоступна.");}
    if(!res.ok)throw new Error("Лист ожидания недоступен.");
    return res.status===204?null:res.json();
  }
  async function reload(){
    const value=await request("/v1/client/waitlist");
    if(!validEntries(value))throw new Error("Некорректный ответ листа ожидания.");
    if(active.current)setEntries(value.entries);
  }
  async function run(action:()=>Promise<void>){
    if(locked.current)return;
    locked.current=true;setBusy(true);setError("");
    try{await action();}catch(e){if(active.current){setEntries(null);setError(e instanceof Error?e.message:"Операция недоступна.");}}
    finally{locked.current=false;if(active.current)setBusy(false);}
  }
  return <View accessibilityLabel="Лист ожидания" style={{gap:8}}>
    <Text style={{fontWeight:"700"}}>Лист ожидания</Text>
    <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void run(reload)}><Text>Проверить лист ожидания</Text></Pressable>
    {bookings.filter(b=>b.state==="CONFIRMED"&&Date.parse(b.starts_at)>Date.now()).map(b=><Pressable key={b.booking_id} accessibilityRole="button" disabled={busy} onPress={()=>void run(async()=>{await request("/v1/client/waitlist","POST",{mode:"EARLIER",booking_id:b.booking_id});await reload();})}><Text>Найти более раннюю консультацию: {b.specialist_name}</Text></Pressable>)}
    {entries?.length===0?<Text>Нет запросов ожидания.</Text>:null}
    {entries?.map(e=><View key={e.request.id} style={{gap:6}}>
      <Text>{e.request.mode==="EARLIER"?"Более ранняя консультация":"Выбранный специалист"}</Text>
      {e.request.rescheduled?<Text>Перенос выполнен.</Text>:e.hold?<Text>Резервирование: {e.hold.booking_state}. Оформление новой записи доступно в веб-кабинете.</Text>:e.candidates.length===0?<Text>Подходящего времени пока нет.</Text>:e.candidates.map(c=><View key={c.slot.id}>
        <Text>{c.display_name} · {new Date(c.slot.starts_at).toLocaleString("ru-RU")}</Text>
        {e.request.mode==="EARLIER"?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void run(async()=>{
          const result=await request("/v1/client/waitlist/"+encodeURIComponent(e.request.id)+"/reschedule","POST",{slot_id:c.slot.id});
          if(!result||result.booking_id!==e.request.booking_id||result.state!=="CONFIRMED"||Date.parse(result.starts_at)!==Date.parse(c.slot.starts_at))throw new Error("Перенос не подтверждён.");
          if(active.current)onChanged();
        })}><Text>Перенести запись без повторной оплаты</Text></Pressable>:<Text>Оформление новой записи доступно в веб-кабинете.</Text>}
      </View>)}
      <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void run(async()=>{await request("/v1/client/waitlist/"+encodeURIComponent(e.request.id),"DELETE");await reload();})}><Text>Прекратить ожидание</Text></Pressable>
    </View>)}
    {error?<Text accessibilityRole="alert">{error}</Text>:null}
  </View>;
}
