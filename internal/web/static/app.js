(function () {
	'use strict';

	// Copy buttons: <button data-copy="#input-id">.
	document.querySelectorAll('button[data-copy]').forEach(function (btn) {
		btn.addEventListener('click', function (evt) {
			evt.preventDefault();
			var input = document.querySelector(btn.dataset.copy);
			if (!input) {
				return;
			}
			navigator.clipboard.writeText(input.value).then(function () {
				btn.textContent = 'Copied';
			});
		});
	});

	// Forms asking for confirmation: <form data-confirm="Really?">.
	document.querySelectorAll('form[data-confirm]').forEach(function (form) {
		form.addEventListener('submit', function (evt) {
			if (!window.confirm(form.dataset.confirm)) {
				evt.preventDefault();
			}
		});
	});
})();
