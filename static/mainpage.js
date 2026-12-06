// Copyright (c) 2020 by Juliusz Chroboczek.

// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.  IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

'use strict';

// [Sozvon fork] Keep the two code fields to their alphabets as they are
// typed, so a stray character never reaches the submit handler: the room
// number takes digits only, the speaker code letters and digits.
(function() {
    const group = document.getElementById('group');
    if(group)
        group.addEventListener('input', () => {
            const cleaned = group.value.replace(/\D/g, '').slice(0, 8);
            if(cleaned !== group.value)
                group.value = cleaned;
        });
    const code = document.getElementById('speakercode');
    if(code)
        code.addEventListener('input', () => {
            const cleaned = code.value.replace(/[^A-Za-z0-9]/g, '').slice(0, 32);
            if(cleaned !== code.value)
                code.value = cleaned;
        });
})();

// [Sozvon fork] The role decides what the form asks for.  A participant
// needs the room's code; a viewer does not, and showing an empty code field
// to a viewer only invites the question of what leaving it blank means.
function selectedRole() {
    const checked = document.querySelector('input[name="role"]:checked');
    return checked ? checked.value : 'speaker';
}

function applyRole() {
    const field = document.getElementById('speakercode-field');
    const hint = document.getElementById('role-hint');
    if(!field)
        return;
    const viewer = selectedRole() === 'viewer';
    field.hidden = viewer;
    if(viewer) {
        const code = document.getElementById('speakercode');
        if(code)
            code.value = '';
    } else {
        const code = document.getElementById('speakercode');
        if(code)
            code.focus();
    }
    if(hint)
        hint.textContent = viewer
            ? '你将以观众身份进入：可以看和听，不能发言。'
            : '对话者需要房间的授权码，可以向房间里的所有人发言。';
}

for(const radio of document.querySelectorAll('input[name="role"]'))
    radio.addEventListener('change', applyRole);
applyRole();

document.getElementById('groupform').onsubmit = async function(e) {    e.preventDefault();
    clearError();
    let groupinput = document.getElementById('group')
    let codeinput = document.getElementById('speakercode');
    let button = document.getElementById('submitbutton');

    let group = groupinput.value.trim();
    if(group === '')
        return;

    // [Sozvon fork] Room numbers are eight digits and speaker codes mix
    // letters with digits.  Checked here so a typo is caught before a round
    // trip, and with a message that says what is wrong.
    if(!/^\d{8}$/.test(group)) {
        displayError('房间号必须是 8 位数字。');
        return;
    }
    let code = codeinput ? codeinput.value.trim() : '';
    const role = selectedRole();
    if(role === 'speaker' && code === '') {
        displayError('对话者需要授权码。没有授权码请改选「观众」。');
        return;
    }
    if(code !== '' && !/^(?=.*[A-Za-z])(?=.*\d)[A-Za-z0-9]{4,32}$/.test(code)) {
        displayError('授权码只能是字母和数字的组合，长度 4–32 位。');
        return;
    }

    // [Sozvon fork] Remember the speaker code for the room page, which
    // fills it into the password field.  An empty code clears it, so a
    // visitor who removes the code joins as an observer next time.
    try {
        if(code)
            sessionStorage.setItem('sozvon-speaker-code', code);
        else
            sessionStorage.removeItem('sozvon-speaker-code');
    } catch(e) { /* private mode: the code is typed again in the room */ }

    let url = '/group/' + group + '/';
    let statusUrl = url + '.status.json';

    try {
        groupinput.disabled = true;
        button.disabled = true;
        try {
            let resp = await fetch(statusUrl, {
                method: 'HEAD',
            });
            if(!resp.ok) {
                if(resp.status === 404)
                    displayError('No such group');
                else
                    displayError(`The server said: ${resp.status} ${resp.statusText}`);
                return;
            }
        } catch(e) {
            displayError(`Couldn't connect: ${e.toString()}`);
            return;
        }
    } finally {
        groupinput.disabled = false;
        button.disabled = false;
    }

    location.href = url;
};

var clearErrorTimeout = null;

function displayError(message) {
    clearError();
    let p = document.getElementById('errormessage');
    p.textContent = message;
    clearErrorTimeout = setTimeout(() => {
        let p = document.getElementById('errormessage');
        p.textContent = '';
        clearErrorTimeout = null;
    }, 2500);
}

function clearError() {
    if(clearErrorTimeout != null) {
        clearTimeout(clearErrorTimeout);
        clearErrorTimeout = null;
    }
}

async function listPublicGroups() {
    let div = document.getElementById('public-groups');
    let table = document.getElementById('public-groups-table');

    let l;
    try {
        let r = await fetch('/public-groups.json');
        if(!r.ok)
            throw new Error(`${r.status} ${r.statusText}`);
        l = await r.json();
    } catch(e) {
        table.textContent = `Couldn't fetch groups: ${e}`;
        div.classList.remove('nogroups');
        div.classList.add('groups');
        return;
    }

    if (l.length === 0) {
        table.textContent = '(No groups found.)';
        div.classList.remove('groups');
        div.classList.add('nogroups');
        return;
    }

    div.classList.remove('nogroups');
    div.classList.add('groups');

    for(let i = 0; i < l.length; i++) {
        let group = l[i];
        let tr = document.createElement('tr');
        let td = document.createElement('td');
        let a = document.createElement('a');
        a.textContent = group.displayName || group.name;
        a.href = group.location;
        td.appendChild(a);
        tr.appendChild(td);
        let td2 = document.createElement('td');
        if(group.description)
            td2.textContent = group.description;
        tr.appendChild(td2);
        let td3 = document.createElement('td');
        if(!group.redirect) {
            let locked = group.locked ? ', locked' : '';
            td3.textContent = `(${group.clientCount} clients${locked})`;
        } else {
            td3.textContent = '(remote)';
        }
        tr.appendChild(td3);
        table.appendChild(tr);
    }
}


listPublicGroups();
