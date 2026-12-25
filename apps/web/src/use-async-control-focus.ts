"use client";
import {useEffect,useLayoutEffect,useRef} from "react";

// Restore only a control whose focus was lost by this scope's own update.
// A deliberate focus move outside the scope invalidates the saved origin.
export function useAsyncControlFocus(busy:boolean){
 const scope=useRef<HTMLElement|null>(null),fallback=useRef<HTMLButtonElement|null>(null),origin=useRef<HTMLElement|null>(null);
 function capture(){
  const active=document.activeElement;
  if(active instanceof HTMLElement&&scope.current?.contains(active))origin.current=active;
 }
 function clear(){origin.current=null;}
 function needsFallback(){
  return !!origin.current&&(document.activeElement===document.body||document.activeElement===document.documentElement||scope.current?.contains(document.activeElement));
 }
 useEffect(()=>{
  const moved=(event:FocusEvent)=>{if(event.target!==document.body&&event.target!==document.documentElement&&event.target instanceof Node&&!scope.current?.contains(event.target))clear();};
  document.addEventListener("focusin",moved);return()=>document.removeEventListener("focusin",moved);
 },[]);
 useLayoutEffect(()=>{
  if(busy||!origin.current)return;
  const previous=origin.current;clear();
  if(document.activeElement!==document.body&&document.activeElement!==document.documentElement)return;
  if(previous.isConnected&&!previous.matches(":disabled"))previous.focus();
  else fallback.current?.focus();
 });
 return {scope,fallback,capture,clear,needsFallback};
}
