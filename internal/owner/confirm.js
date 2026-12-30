// Prints "yes" if the user showed who they are, or "no: " and why not.
ObjC.import('LocalAuthentication');

function run(argv) {
	const eitherWay = 2; // LAPolicyDeviceOwnerAuthentication: Touch ID or the password
	const context = $.LAContext.alloc.init;
	let answer = '';
	context.interactionNotAllowed = argv[1] === 'quiet';
	context.evaluatePolicyLocalizedReasonReply(eitherWay, argv[0], (ok, error) => {
		answer = ok ? 'yes' : 'no: ' + ObjC.unwrap(error.localizedDescription);
	});
	while (answer === '') {
		$.NSRunLoop.currentRunLoop.runUntilDate($.NSDate.dateWithTimeIntervalSinceNow(0.05));
	}
	return answer;
}
