package cully

import (
	"os/exec"
	"testing"
)

func TestOptionsLabelFocusDoesNotCloseBeforeCheckboxActivation(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	cmd := exec.Command(node, "-e", `
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');
const listeners = {}, pending = [];
const document = {body:{}, activeElement:null, querySelector:()=>null,getElementById:()=>null,querySelectorAll:()=>[],
 addEventListener:(name,fn)=>{(listeners[name] ||= []).push(fn)}};
vm.runInNewContext(fs.readFileSync('ui_static/a11y.js','utf8'),{
 document, window:{addEventListener(){}}, location:{hash:'#/new'},
 MutationObserver:class{observe(){}}, Element:class{}, setTimeout:fn=>pending.push(fn), WeakRef
});
pending.length = 0;
const checkbox = {}, outside = {};
const menu = {open:true,isConnected:true,contains:node=>node===checkbox};
const summary = {closest:()=>menu};
// Browser label activation briefly focuses the surrounding main, then forwards focus.
for (const fn of listeners.focusout) fn({target:summary,relatedTarget:outside});
assert.equal(menu.open,true,'must remain open during label default activation');
document.activeElement = checkbox;
while (pending.length) pending.shift()();
assert.equal(menu.open,true,'checkbox focus must preserve Options');
for (const fn of listeners.focusout) fn({target:summary,relatedTarget:outside});
document.activeElement = outside;
while (pending.length) pending.shift()();
assert.equal(menu.open,false,'real focus departure still closes Options');
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Options focus regression: %v\n%s", err, out)
	}
}

func TestPreferencesRouteHasOwnPageTitle(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	cmd := exec.Command(node, "-e", `
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');
const pending = [];
const heading = {classList:{contains:()=>false}, textContent:'Setup', setAttribute(){}};
const main = {querySelector:()=>null, querySelectorAll:()=>[], prepend(){}, setAttribute(){}};
const document = {title:'Cully', body:{}, activeElement:null, documentElement:{classList:{add(){},remove(){}}},
 querySelector:(s)=>s.startsWith('main.view')?main:null, getElementById:()=>null, querySelectorAll:()=>[],
 createElement:()=>heading, addEventListener(){}};
const window = {addEventListener(){}};
vm.runInNewContext(fs.readFileSync('ui_static/a11y.js','utf8'),{
 document, window, location:{hash:'#/preferences'},
 MutationObserver:class{observe(){}}, Element:class{}, setTimeout:fn=>pending.push(fn), WeakRef, Date
});
while (pending.length) pending.shift()();
assert.equal(window.cullyViewTitle, 'Preferences · ');
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Preferences title: %v\n%s", err, out)
	}
}
