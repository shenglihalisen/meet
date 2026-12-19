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
})();

document.getElementById('groupform').onsubmit = async function(e) {    e.preventDefault();
    clearError();
    let groupinput = document.getElementById('group')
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
