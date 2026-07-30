#import <LocalAuthentication/LocalAuthentication.h>
#import <Foundation/Foundation.h>

bool authenticateUser(const char* reasonStr) {
    LAContext *context = [[LAContext alloc] init];
    NSError *error = nil;
    NSString *reason = [NSString stringWithUTF8String:reasonStr];
    
    if ([context canEvaluatePolicy:LAPolicyDeviceOwnerAuthenticationWithBiometrics error:&error]) {
        dispatch_semaphore_t sema = dispatch_semaphore_create(0);
        __block bool success_flag = false;
        
        [context evaluatePolicy:LAPolicyDeviceOwnerAuthenticationWithBiometrics
                localizedReason:reason
                          reply:^(BOOL success, NSError *evalError) {
            success_flag = success;
            dispatch_semaphore_signal(sema);
        }];
        
        dispatch_semaphore_wait(sema, DISPATCH_TIME_FOREVER);
        return success_flag;
    } else {
        // Fallback to standard password auth if biometrics are unavailable
        if ([context canEvaluatePolicy:LAPolicyDeviceOwnerAuthentication error:&error]) {
             dispatch_semaphore_t sema = dispatch_semaphore_create(0);
             __block bool success_flag = false;
             
             [context evaluatePolicy:LAPolicyDeviceOwnerAuthentication
                     localizedReason:reason
                               reply:^(BOOL success, NSError *evalError) {
                 success_flag = success;
                 dispatch_semaphore_signal(sema);
             }];
             
             dispatch_semaphore_wait(sema, DISPATCH_TIME_FOREVER);
             return success_flag;
        }
    }
    return false;
}
