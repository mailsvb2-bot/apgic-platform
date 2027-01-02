import React from 'react';
const listeners=new Set();
export const AppState={currentState:'active',addEventListener(_,fn){listeners.add(fn);return {remove(){listeners.delete(fn)}}}};
window.setAppState=state=>{AppState.currentState=state;for(const listener of [...listeners])listener(state)};
function props(p){return {'aria-label':p.accessibilityLabel,'aria-hidden':p.accessibilityElementsHidden||undefined,role:p.accessibilityRole,'aria-checked':p.accessibilityState?.checked,style:p.style?.display?{display:p.style.display}:undefined}}
export const View=p=>React.createElement('div',props(p),p.children);
export const Text=p=>React.createElement('span',props(p),p.children);
export const Pressable=p=>React.createElement('button',{...props(p),disabled:p.disabled,onClick:p.onPress},p.children);
export const TextInput=p=>React.createElement('input',{...props(p),value:p.value,onChange:e=>p.onChangeText(e.target.value)});
export const Linking={openURL:async url=>{if(typeof window.onTestOpenURL==='function')return window.onTestOpenURL(url);throw new Error('No external media in this emulator')}};
